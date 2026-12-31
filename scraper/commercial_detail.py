"""Review evidence from the primary property panel, collected with the gallery.

No HTML, excerpts, contacts or inferred positions cross this boundary. The
worker also binds the result to the current observation and its area and ask.
"""
import json
import re
from datetime import datetime, timedelta, timezone
from decimal import Decimal

from listing_fields import clean, floor_value, storeys, vat_value

RULE = "imot-commercial-v1"
KINDS = {
    "magazin": "Магазин", "ofis": "Офис", "zavedenie": "Заведение",
    "sklad": "Склад", "promishleno-pomeshtenie": "Пром. помещение", "hotel": "Хотел",
}
BUSINESS = {
    "Търговски комплекс", "Фабрика/завод", "Автомивка", "Автосервиз",
    "Бензиностанция/газстанция", "Аптека", "Клиника", "Лекарски кабинет",
    "Стоматологичен кабинет", "Банков офис", "Детски център", "Дом за възрастни хора",
    "Фитнес зала", "Фризьорски/козметичен салон", "Спа/соларно студио",
    "Фотографско студио", "Ферма", "Соларен парк",
}
URL = re.compile(
    r"https://www\.imot\.bg/obiava-(([12])[a-z]([0-9]{15}))-(prodava|dava-pod-naem)-"
    r"(" + "|".join(KINDS) + r"|biznes-imot)-grad-sofiya(?:-[a-z0-9]+)*")
AMOUNT = r"([0-9]{1,9}(?: [0-9]{3}){0,2}(?:[.,][0-9]{1,2})?)"
TRANSLITERATE = str.maketrans(dict(zip(
    "абвгдежзийклмнопрстуфхцчшщъьюя",
    "a b v g d e zh z i y k l m n o p r s t u f h ts ch sh sht a y yu ya".split())))


def slugify(label):
    return "-".join(re.findall("[a-z0-9]+", clean(label).translate(TRANSLITERATE)))


def district_agrees(url, header):
    city, _, district = " ".join((header.text or "").split()).partition(", ")
    tail = url.partition("-grad-sofiya-")[2]
    return (city == "град София" and district != "" and "," not in district
            and slugify(district) == re.split("-(?:ul|bul|pl|bl)-", tail, maxsplit=1)[0])


_STREET_LABEL = re.compile(
    r"(?:ул|бул|пл)\. [а-я][а-я .\-]{1,61}(?: i{1,3}| iv)?|"
    r"ул\. (?:8-ми декември|6-ти септември|11-ти август|[1-9][0-9]{0,2})", re.I)
_NOT_A_NAME = re.compile(
    r"\b(?:ул|бул|пл|кв|бл|блок|офис|ет|етаж|вх|вход|ап|номер|до|срещу|между|без|или|зад|над|под|"
    r"пред|ъгъл|района|адрес|посока|близо|сграда|комплекс|метра|партер|не)\b|"
    r"\b(?:аген|брокер|телефон|метро|паркиран|контакт|посредник|няма|неизвест|непосоч|"
    r"посочен|запитван|договарян|информаци|уточняв|скрит|аноним|наемодател|оглед)", re.I)


def invalid_road_name(name):
    return bool(_NOT_A_NAME.search(name))


def street_heading(header):
    """Read one visible primary road. Alone it can only challenge a claim."""
    field = _one(header.xpath("./div"))
    if field is None or len(header) != 1 or not whole(field) or (field.tail or "").strip():
        return None
    label = _text(field)
    if not _STREET_LABEL.fullmatch(label) or invalid_road_name(label.split(" ", 1)[1]):
        return None
    return label


def street_label(header, url):
    """Keep the original Bulgarian spelling only when the complete URL agrees.

    A wholly numeric street still requires district-specific registry support
    in the worker. Never interpret any number as a building or entrance.
    """
    label = street_heading(header)
    if label and len(re.findall(r"-(?:ul|bul|pl|bl)-", url)) == 1 and url.endswith("-" + slugify(label)):
        return label
    return None


def identity(url):
    m = URL.fullmatch(url)
    if m and (m[2] == "1") == (m[4] == "prodava"):
        return m[1], m[5]
    return None


def _text(node):
    return " ".join("".join(node.itertext()).split())


def _one(nodes):
    return nodes[0] if len(nodes) == 1 else None


def commercial_kind(title, code, slug):
    prefix = "продава " if code[0] == "1" else "дава под наем "
    possible = BUSINESS if slug == "biznes-imot" else [KINDS[slug]]
    return _one([k for k in possible if clean(title) == prefix + clean(k)])


_UNRELATED = re.compile(
    r"dealer|contacts?|agency|broker|related|recommend|similar|other[-_]?ads|hidden|invisible|old[-_]?price|previous", re.I)
_INVISIBLE = re.compile(
    r"(?:^|;)\s*(?:display\s*:\s*none|(?:content-)?visibility\s*:\s*(?:hidden|collapse)|"
    # Negative opacity is clamped to zero. Accept signed zero and exponents.
    r"opacity\s*:\s*(?:\+?(?:0+(?:\.0*)?|\.0+)|-(?:\d+(?:\.\d*)?|\.\d+))"
    r"(?:e[+-]?\d+)?%?)\s*(?:!\s*important\s*)?(?:;|$)", re.I)


def _hidden(node):
    return (node.tag in ("template", "script", "noscript", "style")
            or node.get("hidden") is not None or node.get("aria-hidden", "").strip().lower() == "true"
            or _INVISIBLE.search(re.sub(r"/\*.*?\*/", "", node.get("style", ""), flags=re.S)))


def _visible(node):
    return not (_UNRELATED.search(node.get("class", "") + " " + node.get("id", "")) or _hidden(node))


def primary(node):
    # Do not let a single secondary card fill in for a missing primary field.
    # The portal's H1 lives in a separate sticky panel, checked by ad code.
    return _visible(node) and all(_visible(ancestor) for ancestor in node.iterancestors())


def whole(node):
    return primary(node) and all(_visible(n) for n in node.iterdescendants() if isinstance(n.tag, str))


def title_consistent(title, location):
    # The real title can be inside .contactsBox. That exception does not
    # permit a hidden title, hidden identifier or contradictory second street.
    if not whole_title(title):
        return False
    # A second transaction or sold badge after the main title can sit in
    # a sibling, nested status tag or bare text after the reference span.
    extras = "\n".join(part for child in title for part in (
        _text(child) if isinstance(child.tag, str) else "", child.tail or ""))
    if (re.search(r"\b(?:продава|дава под наем)\b", clean(extras))
            or withdrawn(extras, rental=clean(title.text or "").startswith("дава под наем "))):
        return False
    places = [_text(n) for n in title.xpath("./div") if clean(_text(n)).startswith("град ")]
    if places and places != [" ".join((location.text or "").split())]:
        return False
    roads = [slugify(_text(n)) for n in title.xpath("./div") if re.match(r"(ул|бул|пл)[. ]", clean(_text(n)))]
    return not roads or (len(roads) == 1 and roads == [slugify(_text(n)) for n in location.xpath("./div")])


def whole_title(title):
    return (all(_visible(n) for n in title.iter() if isinstance(n.tag, str))
            and all((_visible(n) or (n.get("class") == "contactsBox" and not _hidden(n)))
                    for n in title.iterancestors()))


def _positive(value):
    n = Decimal(value.replace(" ", "").replace(",", "."))
    return format(n, ".2f") if 0 < n < 10**10 else None


def _unique_keys(pairs):
    # Default JSON decoding lets the last price, issuer or SKU silently win.
    item = dict(pairs)
    if len(item) != len(pairs):
        raise ValueError("ambiguous structured object")
    return item


def _scripts(doc, *, strict=False):
    for node in doc.xpath("//script[@type]"):
        if node.get("type").partition(";")[0].strip().lower() != "application/ld+json":
            continue
        try:
            if not all(_visible(n) for n in node.iterancestors()):
                raise ValueError("inactive structured data")
            root = json.loads(node.text or "", object_pairs_hook=_unique_keys)
        except (ValueError, RecursionError):
            if strict:
                raise ValueError("invalid or ambiguous structured data") from None
            continue
        yield root


def _primary_objects(root):
    for data in root if isinstance(root, list) else [root]:
        if isinstance(data, dict):
            yield data
            graph = data.get("@graph")
            if isinstance(graph, list):
                yield from (x for x in graph if isinstance(x, dict))


def structured(doc):
    for root in _scripts(doc):
        yield from _primary_objects(root)


def offer_is_current(offer, *, now=None):
    """Do not outlive an advertised deadline during the seven-day review window."""
    now = now or datetime.now(timezone.utc)
    availability = offer.get("availability")
    if availability is not None and (not isinstance(availability, str) or not re.fullmatch(
            r"(?:https?://schema[.]org/)?(?:InStock|LimitedAvailability)", availability)):
        return False
    # An additional rate, reference quantity or billing unit may be for
    # something other than the total/monthly catalogue amount.
    if any(offer.get(k) is not None for k in ("priceSpecification", "unitCode", "unitText", "billingDuration")):
        return False
    for field in ("priceValidUntil", "validThrough", "availabilityEnds", "validFrom", "availabilityStarts"):
        if field not in offer:
            continue
        raw = offer[field]
        if not isinstance(raw, str):
            return False
        try:
            boundary = datetime.fromisoformat(raw)
        except ValueError:
            return False
        opening = field in ("validFrom", "availabilityStarts")
        # A date without a zone is ambiguous at midnight. Require the
        # whole interval to be safe even at Sofia's earliest change of day.
        if boundary.tzinfo is None:
            boundary = boundary.replace(tzinfo=timezone.utc if opening else timezone(timedelta(hours=3)))
        if (opening and boundary > now) or (not opening and boundary <= now + timedelta(days=7)):
            return False
    return True


def bound_offer(data, url, code):
    """Check optional transaction statements. Absence adds no evidence."""
    if "businessFunction" in data:
        action = data["businessFunction"]
        if isinstance(action, dict) and set(action) == {"@id"}:
            action = action["@id"]
        expected = "Sell" if code.startswith("1") else "LeaseOut"
        if not isinstance(action, str) or not re.fullmatch(r"https?://purl[.]org/goodrelations/v1#" + expected, action):
            return False
    item = data.get("itemOffered")
    return (offer_is_current(data) and isinstance(item, dict) and item.get("sku") == code
            and item.get("url", url) == url and item.get("@type") == "Product")


_OFFER_TYPE = re.compile(r"(?:https?://schema[.]org/|schema:)?(?:Aggregate)?Offer")


def _matching_offers(root, url, code):
    """Unusual shapes and nested offers can veto but never supply terms.

    Walk local JSON only. No expansion of external contexts or links. A
    differently identified offer in a recommendation list is not a match.
    """
    def matches(obj):
        return isinstance(obj, dict) and (
            obj.get("sku") == code or obj.get("url") == url or obj.get("@id") == url)

    primary = {id(o) for o in _primary_objects(root)}
    stack = [(root, False, False)]
    while stack:
        node, in_offers, parent_matches = stack.pop()
        if isinstance(node, list):
            stack.extend((child, in_offers, parent_matches) for child in node)
            continue
        if not isinstance(node, dict):
            continue
        kind = node.get("@type")
        types = kind if isinstance(kind, list) else [kind]
        is_offer = in_offers or any(isinstance(t, str) and _OFFER_TYPE.fullmatch(t) for t in types)
        if is_offer and (parent_matches or matches(node) or matches(node.get("itemOffered"))
                         or node.get("url") is None):
            if id(node) not in primary or kind != "Offer":
                raise ValueError("ambiguous secondary offer")
            yield node
        for key, child in node.items():
            if isinstance(child, (dict, list)) and key != "@context":
                stack.append((child, key == "offers", key == "offers" and matches(node)))


def linked_offer(doc, url, code, *, optional=False):
    """Absence can allow a text-only proposal. Malformed or ambiguous data cannot."""
    found = []
    try:
        for root in _scripts(doc, strict=True):
            for data in _matching_offers(root, url, code):
                if data.get("url") != url or not bound_offer(data, url, code):
                    return None
                found.append(data)
    except ValueError:
        return None
    if optional and not found:
        return {}
    return _one(found)


def _paragraphs(node):
    # Preserve line and block boundaries without interpreting markup as text.
    if node.text:
        yield node.text
    for child in node:
        if child.tag in ("p", "div", "br", "li"):
            yield "\n"
        if isinstance(child.tag, str) and _visible(child):
            yield from _paragraphs(child)
        if child.tag in ("p", "div", "li"):
            yield "\n"
        if child.tail:
            yield child.tail


_DESCRIPTIONS = ('//div[contains(concat(" ",normalize-space(@class)," ")," moreInfo ")]'
                 '/div[contains(concat(" ",normalize-space(@class)," ")," text ")]')


def property_prose(doc):
    """Return intact property prose and separate visible text for vetoes only."""
    nodes = doc.xpath(_DESCRIPTIONS)
    description = _one(nodes)
    # Mixed markup or a changed layout can contradict a precise claim, but
    # cannot authorize a value. Never pass fragments to a positive matcher.
    if (description is not None and description.get("class") == "text"
            and description.getparent().get("class") == "moreInfo" and whole(description)):
        text = "".join(_paragraphs(description))
        return text, text
    return "", "\n".join("".join(_paragraphs(n)) for n in nodes if primary(n))


def property_text(doc):
    return property_prose(doc)[0]


# A sentence must state a fact about the property or its asking price.
# Bare mentions ("партерен вход", "комисиона без ДДС") are not sufficient.
_SUBJECT = r"(?:магазинът|имотът|офисът|обектът|помещението|заведението|складът)"
_LEVEL = (r"партер(?:ен етаж|ния етаж)?|сутерен|(?:[1-9][0-9]?(?:-?(?:ви|ри|ти|ми|и))?|"
          r"първи|втори|трети|четвърти|пети|шести|седми|осми|девети|десети) етаж")
_ORDINAL = ("първи", "втори", "трети", "четвърти", "пети", "шести", "седми", "осми", "девети", "десети")
_STATEMENT = re.compile(
    r"(?:(?:етаж\s*[:\-]\s*(?P<label>[1-9][0-9]?|" + _LEVEL + r"))|"
    + _SUBJECT + r" (?:е|се намира|е разположен[о]?) (?:на|в) (?P<level>" + _LEVEL + r"))"
    r"(?=$|,| в | с | на )")
_OTHER_LEVEL = re.compile(
    r"\b(?:нива|ниво|етажа|двуетаж\w*|полусутерен\w*|надпартер\w*|мецанин|галерия|"
    r"сутерен\w*|мазе|партер\w*|етаж\w*|ет\.)")
_VAT = re.compile(
    r"(?:(?:обявената |наемната |посочената )?цена(?:та)?|(?:обявеният |месечният )?наем(?:ът)?) "
    r"(?:е )?(с|без)(?: включено?)? ддс(?=$|[ ,])")
_SCOPE = re.compile(
    r"контакт|агент|агенци|брокер|оглед|посредни|комисион|такс[аи]|депозит|паркинг|паркомясто|"
    r"поддръжка|пример|възможн|друг[иао]|предлагаме и|съсед|допълнител[ен]|алтернатив|ключове|"
    r"стар[аи] (?:информаци|цен|оферт)|предишн|не важи|отменен")
_QUALIFIER = re.compile(r"\?|\b(?:ако|или|но|освен|вместо|между|преди|също|до)\b|,\s*(?:\d|и\b|без\b)")
_NON_CURRENT = re.compile(r"не важи|вече не|отменен|неактуал|не се предлага|пример(?:ен|на|но| за|:)|"
                          r"вариант [0-9]|предишн[аеои] (?:обяв|цен|услови)", re.I)
_LIMITED = re.compile(
    r"\bдруг(?:а|о|и|ият|ия)? (?:магазин|обект|офис|имот|помещение)|"
    r"\b(?:два|две|три|четири|няколко|[2-9]) (?:магазина|обекта|офиса|имота|помещения)|"
    r"\bстар[аи] (?:информаци|цен|оферт)|изтекл|не се (?:отдава|продава)|за пример\b|"
    r"(?:^|[.!;]) *(?:(?:ако|само|освен|при условие|при сключване|вместо)\b|за (?:парко|първ|втор))|"
    r"(?:^|[.!;]) *(?:гараж(?:ът|а)?\b|офисът ни\b|(?:продаваме|отдаваме|предлагаме) и\b)|"
    r"\b(?:второ|друго|първо) помещение\b")
_LISTING = r"(?:обявата|офертата|тази (?:обява|оферта))"
_STATUS = (r"(?:^|[.!;\n])\s*(?:статус(?: на (?:имота|обекта|обявата|офертата))?\s*[:–—-]\s*)?"
           r"(?:вече\s+)?")
_WITHDRAWAL = re.compile(
    r"\b" + _LISTING + r"\s+(?:вече\s+)?(?:е\s+(?:вече\s+)?)?(?:временно\s+)?"
    r"(?:деактивирана|закрита|спряна|преустановена|изтрита|премахната|отменена)\b|"
    r"\b" + _LISTING + r"\s+(?:вече\s+)?не е валидна\b|"
    r"\b(?:" + _LISTING + "|" + _SUBJECT + ")"
    r"\s+(?:вече\s+)?(?:(?:не\s+е|не\s+са)\s+(?:актуал|налич|свобод|актив)|"
    r"(?:е\s+(?:вече\s+)?)?(?:неактуал|неактив|свален|изтек[лъ]|заличен|архивиран|"
    r"прекратен|оттеглен|продаден|резервиран|капариран)|"
    r"не се предлага)|"
    + _STATUS + r"(?:(?:продаден|капариран|резервиран|деактивиран|неактивен|неактивн|неактуалн)[ао]?|"
    r"изтекла|свалена обява)\s*(?:[.!;\n]|$)", re.I)
_LET = re.compile(
    r"\b(?:" + _LISTING + "|" + _SUBJECT + ")"
    r"\s+(?:вече\s+)?(?:(?:е\s+(?:вече\s+)?)?(?:отдаден|нает[ао]?\b)|не се (?:отдава|дава под наем))|"
    + _STATUS + r"(?:отдаден|нает)[ао]?(?: под наем)?\s*(?:[.!;\n]|$)", re.I)


def withdrawn(text, *, rental):
    """A positive statement of withdrawal vetoes both terms and location."""
    # A tenant in place is compatible with a sale of the property.
    return bool(_WITHDRAWAL.search(text) or (_LET.search(text) if rental else
                re.search(r"\b(?:вече\s+)?не се продава\b", text, re.I)))


def text_signals(text, *, warnings=False, rental=True, kind=None):
    """Only complete assertions can supply values. Prefixes can veto a label."""
    levels, terms = set(), set()
    if len(text) > 20000 or _NON_CURRENT.search(text) or (not warnings and _LIMITED.search(clean(text))):
        return levels, terms, True
    remaining = []
    prior_scope = False
    for part in re.split(r"[;!\n]|\.(?!\d)", text):
        s = clean(part)
        if not s:
            continue
        inherited, prior_scope = prior_scope, bool(_SCOPE.search(s))
        if inherited or prior_scope or _QUALIFIER.search(s):
            remaining.append(s)
            continue
        if m := (_STATEMENT.match(s) if warnings else _STATEMENT.fullmatch(s)):
            subject = s.split()[0]
            if (kind and subject in ("магазинът", "офисът", "складът", "заведението")
                    and not subject.startswith(clean(kind))):
                remaining.append(s)
                continue
            phrase = m["label"] or m["level"]
            word = phrase.split()[0]
            if word in _ORDINAL:
                level = _ORDINAL.index(word) + 1
            else:
                level = floor_value(phrase.replace("партерния етаж", "партер"))
            if level is not None:
                levels.add(level)
            s = s[m.end():]
        remaining.append(s)
        if not rental and re.search(r"\b(?:наем|месеч)", s):
            continue
        if m := (_VAT.match(s) if warnings else _VAT.fullmatch(s)):
            terms.add("excluded" if m[1] == "без" else "included")
        if s in ("върху наема не се начислява ддс", "върху цената не се начислява ддс",
                 "за имота не се начислява ддс", "за обекта не се начислява ддс"):
            terms.add("not_charged")
    return levels, terms, bool(_OTHER_LEVEL.search(" ".join(remaining)))


def _resolve(label, parse, mentions, *, ambiguous=False):
    """Do not fill an unrecognised or a contradictory structured field from prose."""
    values = {parse(x) for x in label}
    if len(mentions) > 1 or len(values) > 1 or (values and mentions and values != mentions):
        return {"status": "conflict"}
    if values:
        item = values.pop()
        if item is None:
            return {"status": "unparsed"}
        return {"status": "structured", "value": item}
    if mentions:
        if ambiguous:
            return {"status": "ambiguous"}
        return {"status": "text", "value": next(iter(mentions))}
    return {"status": "absent"}


_MONTH = re.compile(r"(?:(?:на|за|per) |/ *)?(?:месец|мес\.|month)|месечно|monthly")
_RATE = re.compile(r"\( *[\d., ]+ *€ */ *[mм][²2] *\)")


def price_notes(price, amount, *, rental):
    """Allow the primary price, secondary calculation, VAT and monthly unit only.

    Excluding a list of known daily units still accepts unexpected periods,
    alternative amounts and terms split across DOM nodes.
    """
    notes = []
    pieces = [price.text or ""]
    for child in price:
        pieces.extend(("", child.tail or ""))
        if child is amount or not isinstance(child.tag, str) or not _visible(child):
            continue
        # A visible rate such as "на ден" must still veto a monthly binding
        # when this child has a hidden icon or a nested price-history node.
        intact = whole(child)
        text = clean(_text(child) if intact else "".join(_paragraphs(child)))
        if not text:
            continue
        if "priceHistory" in child.get("class", "").split() and text == "история на цената":
            continue
        if "ддс" in text:
            # Unknown labels can be kept as unparsed. Never ignore a
            # period, amount or measuring unit inside that same element.
            if re.search(r"[/€$\d]|\b(?:на|за|per)\b|месец|седмиц|годин|час|седмич|годишн|сезон|дневн|"
                         r"нощув|тримесеч|почасов|кв[.]|daily|annual|monthly|weekly|yearly|hourly", text):
                return None
            notes.append(text if intact else "")
            continue
        if not _RATE.fullmatch(text):
            pieces[-2] = text
    unit = clean(" ".join(pieces))
    if unit and not (rental and _MONTH.fullmatch(unit)):
        return None
    return notes


def corroborate_vat(title, result):
    # The sticky copy is a veto, never a fallback for a missing primary
    # field. A generic message or an unrelated agency card is not a label.
    if "value" not in result:
        return result
    for box in title.xpath('ancestor::div[@class="contactsBox"][1]'):
        for node in box.xpath('.//*[contains(concat(" ",normalize-space(@class)," ")," PriceInfo ")]'):
            if not whole_title(node):
                continue
            text = _text(node)
            if "ддс" in clean(text) and vat_value(text) != result["value"]:
                return {"status": "conflict"}
    return result


MATERIALS = {"тухла": "brick", "панел": "panel", "епк": "epk", "пк": "pk",
             "гредоред": "timber", "метална конструкция": "metal"}
BUILDING_LABELS = {"строителство", "година на строителство", "тец", "газ"}


def building_fields(values, level, *, current_year=None):
    """Only explicit labels. No assumptions about utilities in service or completion."""
    attributes = {}
    current_year = current_year or datetime.now(timezone.utc).year
    if level.get("status") == "structured" and (total := storeys(_one(values.get("етаж", [])))):
        attributes["storeys"] = total
    gas = clean(_one(values.get("газ", [])) or "")
    if gas in ("да", "не"):
        attributes["gas"] = gas == "да"
    heating = clean(_one(values.get("тец", [])) or "")
    treatments = {"да": "yes", "не": "no", "лок.отопл.": "local", "лок. отопл.": "local"}
    if heating in treatments:
        attributes["tec"] = treatments[heating]
    material = clean(_one(values.get("строителство", [])) or "")
    years = list(values.get("година на строителство", []))
    if pair := re.fullmatch(r"([а-я ]{2,24}), *([12][0-9]{3} г\.?)", material):
        material = pair[1]
        if material in MATERIALS:
            years.append(pair[2])
    elif dated := re.fullmatch(
            r"([а-я ]{2,24}), *въведен в експлоатация ([12][0-9]{3})(?: *[-–] *([12][0-9]{3}))? г\.?", material):
        # A commissioning interval is not a completion date, permission
        # to operate a business, or a request to choose a representative year.
        material = dated[1]
        start, end = int(dated[2]), int(dated[3] or dated[2])
        if material in MATERIALS and not years and 1800 <= start <= end <= current_year:
            attributes["commissioning"] = [start, end]
    elif pending := re.fullmatch(
            r"([а-я ]{2,24}), *(?:(?:ще бъде|предстои да бъде) )?въведен в експлоатация"
            r"(?: [12][0-9]{3}(?: *[-–] *[12][0-9]{3})? г\.?)?", material):
        # A prospective date (even a date now in the past) and a blank
        # commissioning field say nothing about actual completion.
        material, years = pending[1], []
    if material in MATERIALS:
        attributes["construction"] = MATERIALS[material]
    year = clean(_one(years) or "")
    m = re.fullmatch(r"([12][0-9]{3})(?: г\.?)?", year)
    if m and 1800 <= int(m[1]) <= current_year:
        attributes["year"] = int(m[1])
    return attributes


def commercial_detail(doc, url, *, include_text=True):
    match = identity(url)
    if not match or doc.xpath('//link[@rel="canonical"]/@href') != [url]:
        return None
    code, slug = match
    h1 = _one(doc.xpath('//div[@class="obTitle"]/h1'))
    params = _one(doc.xpath('//div[@class="adParams"]'))
    header = _one(doc.xpath('//div[@class="advHeader"]//div[@class="location"]'))
    price = _one(doc.xpath('//div[@class="adPrice"]/div[@class="price"]'))
    offer = linked_offer(doc, url, code)
    if any(n is None for n in (h1, params, header, price, offer)):
        return None
    if (not all(primary(n) for n in (params, header, price))
            or not title_consistent(h1, header) or not district_agrees(url, header)):
        return None
    if [_text(n) for n in h1.xpath("./span")] != ["Обява: " + code]:
        return None
    kind = commercial_kind(h1.text or "", code, slug)
    loc = " ".join((header.text or "").split()).split(", ")
    if not kind or len(loc) != 2 or loc[0] != "град София" or not 0 < len(loc[1]) <= 100:
        return None
    values = {}
    for n in params.xpath("./div"):
        label = clean(n.text or "").rstrip(":")
        # The portal also spells ТЕЦ with a Latin middle E. This is a
        # complete field name, never a global script replacement.
        if label == "тeц":
            label = "тец"
        if label == "строителство" and len(n.xpath("./strong")) == 2:
            value = ""
            if whole(n) and all(child.tag in ("strong", "br") for child in n):
                value = _text(n).partition(":")[2].strip()
            values.setdefault(label, []).append(value)
            continue
        if label in ("площ", "етаж") or label in BUILDING_LABELS:
            strong = _one(n.xpath("./strong"))
            if strong is None or not whole(strong):
                if label in BUILDING_LABELS:
                    values.setdefault(label, []).append("")
                    continue
                return None
            # A second value can sit in text or a sibling outside <strong>.
            extras = "".join((child.tail or "") + ("" if child is strong or not isinstance(child.tag, str)
                                                   else _text(child)) for child in n)
            values.setdefault(label, []).append("" if extras.strip() else _text(strong))
    area = re.fullmatch(AMOUNT + r"\s*(?:m[²2]|кв\.\s*м\.?)", _one(values.get("площ", [])) or "")
    amount = _one(price.xpath('./div[@class="cena"]'))
    euros = re.fullmatch(AMOUNT + r"\s*€", _text(amount)) if amount is not None and whole(amount) else None
    if not area or not euros or offer.get("priceCurrency") != "EUR":
        return None
    notes = price_notes(price, amount, rental=code[0] == "2")
    if notes is None:
        return None
    size, ask = _positive(area[1]), _positive(euros[1])
    listed = str(offer.get("price", ""))
    if not size or not ask or not re.fullmatch(AMOUNT, listed) or _positive(listed) != ask:
        return None
    description, visible = property_prose(doc)
    if withdrawn(visible, rental=code[0] == "2"):
        return None
    if not include_text:
        description = visible = ""
    levels, terms, multiple = text_signals(description, rental=code[0] == "2", kind=kind)
    if values.get("етаж") or notes:
        # A partial or time-limited statement can contradict a label, but
        # cannot become the sole source of a new level or VAT treatment.
        warning_levels, warning_terms, _ = text_signals(visible, warnings=True, rental=code[0] == "2", kind=kind)
        if values.get("етаж"):
            levels = warning_levels
        if notes:
            terms = warning_terms
    result = {"rule": RULE, "kind": kind, "district": loc[1], "area": size, "price": ask,
              "floor": _resolve(values.get("етаж", []), floor_value, levels, ambiguous=multiple),
              "vat": corroborate_vat(h1, _resolve(notes, vat_value, terms))}
    if label := street_label(header, url):
        result["street_label"] = label
    if attributes := building_fields(values, result["floor"]):
        result["attributes"] = attributes
    return result
