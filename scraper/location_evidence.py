"""Small, review-only location signals from public Imot property sections."""
import math
import re
from urllib.parse import urlsplit

from lxml import etree

from commercial_detail import (KINDS, commercial_kind, district_agrees, invalid_road_name, linked_offer,
                               primary, property_prose, slugify, street_heading, street_label, structured,
                               title_consistent, withdrawn)

RULE = "imot-property-v3"
URL = re.compile(r"https://www\.imot\.bg/obiava-(([12])[a-z][0-9]{15})-(dava-pod-naem|prodava)-"
                 r"([a-z0-9-]+)-grad-sofiya(?:-[a-z0-9]+)*")
STREET = r"(?:ул(?:ица)?|бул(?:евард)?|пл(?:ощад)?)(?:\.\s*|\s+)"
NUMBER = r"[1-9][0-9]{0,3}[а-яa-z]?"
LABEL = r"адрес на (?:магазина|имота|помещението|обекта|заведението|склада|сградата)\s*:\s*"
OFFICE_ADDRESS = r"адрес на офиса\s*:\s*"
ADDRESS_CONTEXT = re.compile(r"(?:\b(?:" + LABEL + "|" + OFFICE_ADDRESS + ")|^" + STREET + r".{0,70}№)", re.I)
NAME = r'[а-яa-z0-9 .\-]{2,65}'
NAMED = re.compile(STREET + r'(?:["„“«](' + NAME + r')["“”»]|([а-яa-z][а-яa-z .\-]{1,63}))\.?', re.I)
ROAD_ONLY = re.compile(r"(?:ул(?:ица)?|бул(?:евард)?|пл(?:ощад)?)(?:\.\s*|\s+)[1-9][0-9]{1,2}\.?", re.I)
MARKED = re.compile(
    r"(?P<street>" + STREET + r'(?:["„“«](?P<quoted>' + NAME + r')["“”»]|(?P<name>' + NAME + r')))'
    r"\s*№\s*(?P<number>" + NUMBER + r")\.?", re.I)
QUOTED = re.compile(
    r"(?P<street>" + STREET + r'["„“«](?P<quoted>' + NAME + r')["“”»])\s+'
    r"(?:(?:номер|No\.|Nº|N°)\s*)?(?P<number>" + NUMBER + r")\.?", re.I)
BUILDING = re.compile(
    r"(?:(?:сграда(?:та)?|имотът|обектът) с )?(?:идентификатор(?: на сградата)?|кадастрален номер)"
    r"\s*[:№]?\s*(68134(?:\.[0-9]{1,9}){3})\.?", re.I)
RISK = re.compile(
    r"контакт|агенци|брокер|срещ[ау]|ориентир|метро|офис(?:ът|а)? на|съсед|в близост|"
    r"паркомясто|оглед|адрес за|наш(?:ия|ият)? офис|\bдо\b|\bдруг|\bс/у\b", re.I)
WITHDRAWN = re.compile(
    r"не (?:е|са) (?:предмет|част|включен)|не се (?:предлага|продава|отдава)|заличен|премахнат|"
    r"съборен|разрушен|изключва|вариант [0-9]|предишн|алтернатив|друг (?:имот|обект|магазин)|"
    r"друг[ао] (?:сграда|помещение)|примерен адрес|неактуал|стар(?:ия[т]?|а|о) адрес", re.I)


# Formal sale descriptions often enumerate a parcel and its building.
# Require a positive subject, a property attribute following the ID and
# the *same* three-part parcel in the text. A unit never supplies a parent.
_IDENTIFIER = r"68134(?:\.[0-9]{1,9}){3}"
_FULL_ID = re.compile(r"(?<![\w.])" + _IDENTIFIER + r"(?!\w|\.\d)")
_FORMAL = re.compile(
    r"\b(?:сграда(?:та е обект)?|сградата) с идентификатор\s*[:№]?\s*(" + _IDENTIFIER
    + r")\s*,\s*(?:със застроена площ|находяща се в гр\.\s*софия\b)", re.I)
_PARCEL = re.compile(
    r"\b(?:поземлен имот|имот|пи) с идентификатор\s*[:№]?\s*(68134(?:\.[0-9]{1,9}){2})(?!\w|\.\d)", re.I)


def formal_buildings(text):
    if len(text) > 20000 or WITHDRAWN.search(text):
        return set()
    parcels = set(_PARCEL.findall(text))
    valid = set()
    for m in _FORMAL.finditer(text):
        context = text[max(0, m.start()-110):m.start()]
        if re.search(r"съсед|чужд|контакт|агенци|ориентир|отсрещ|срещу|\bдо\b|\bне\b|друг|граничи|близост", context, re.I):
            continue
        if m[1].rsplit(".", 1)[0] in parcels:
            valid.add(m[1])
    return valid


def numbered_address(clause, *, labelled=False):
    """Match the whole clause. Never take a prefix of a range, unit or measurement."""
    line = " ".join(clause.split())
    m = MARKED.fullmatch(line)
    if not m and labelled:
        m = QUOTED.fullmatch(line)
    if not m:
        return None
    name = m["quoted"] or m["name"]
    if (not re.search("[а-яa-z]", name, re.I) or RISK.search(name) or invalid_road_name(name)
            or re.search(r"\b(?:ул|бул|пл|бл|вх|ет|кв|офис|тел|вход|ап|номер)\b", name, re.I)
            or re.search(r"\d{5}", name) or re.search("[мm]$", m["number"], re.I)):
        return None
    return f'{m["street"].strip()} №{m["number"]}'


def _bound(doc, url):
    match = URL.fullmatch(url)
    if not match or (match[2] == "1") != (match[3] == "prodava"):
        return None
    if doc.xpath('//link[@rel="canonical"]/@href') != [url]:
        return None
    titles = doc.xpath('//div[@class="obTitle"]/h1')
    if len(titles) != 1:
        return None
    code = [" ".join("".join(n.itertext()).split()) for n in titles[0].xpath("./span")]
    if code != ["Обява: " + match[1]]:
        return None
    title = " ".join((titles[0].text or "").casefold().split())
    prefix = "продава " if match[2] == "1" else "дава под наем "
    if not title.startswith(prefix):
        return None
    if match[4] in KINDS or match[4] == "biznes-imot":
        if not commercial_kind(title, match[1], match[4]):
            return None
        # A conflicting structured identity also invalidates legal IDs and
        # addresses, even if the H1 itself looks plausible.
        if linked_offer(doc, url, match[1], optional=True) is None:
            return None
    return match[4]


def property_evidence(doc, url):
    # A dealer's panel may be the only .location. Position in document order
    # is not evidence that a node belongs to this property.
    slug = _bound(doc, url)
    if not slug:
        return {"rule": RULE, "category": "unavailable"}
    locations = doc.xpath('//div[@class="advHeader"]//div[@class="location"]')
    heading = " ".join(" ".join(locations[0].itertext()).split()) if len(locations) == 1 else ""
    if (not heading.startswith("град София,") or not primary(locations[0])
            or not title_consistent(doc.xpath('//div[@class="obTitle"]/h1')[0], locations[0])):
        return {"rule": RULE, "category": "unavailable"}
    commercial = slug in KINDS or slug == "biznes-imot"
    if commercial and not district_agrees(url, locations[0]):
        return {"rule": RULE, "category": "unavailable"}
    text, visible = property_prose(doc)
    if commercial and withdrawn(visible, rental="-dava-pod-naem-" in url):
        return {"rule": RULE, "category": "unavailable"}
    addresses, buildings, points = set(), set(), set()
    # Only the street subfield, never a district or a block number.
    for child in locations[0].xpath("./div"):
        if not primary(child) or any(not primary(n) for n in child.xpath(".//*")):
            continue
        address = numbered_address(" ".join(child.itertext()))
        if address:
            addresses.add(address)
    numbered_primary = bool(addresses)
    # A bare complete address/ID is accepted only if it is the entire
    # property description. In a longer description require a subject.
    single = " ".join(text.split())
    formal_ids = set(_FULL_ID.findall(single))
    if "-prodava-" in url:
        buildings.update(formal_buildings(single))
    mentioned, named_roads = set(), set()
    road = re.search(r"-(ul|bul|pl)-([a-z0-9-]+)$", url)
    primary_road = street_heading(locations[0]) if commercial else None
    unresolved_address = False
    if primary_road:
        named_roads.add(slugify(primary_road))
    for clause in re.split(r"[;!\n]", text):
        line = " ".join(clause.split())
        if not line:
            continue
        explicit = commercial and ADDRESS_CONTEXT.search(line)
        if len(line) > 160 or RISK.search(line):
            if explicit:
                unresolved_address = True
            if len(line) > 160:
                continue
            if MARKED.fullmatch(line):
                mentioned.add(line)
            continue
        label = re.match(LABEL, line, re.I)
        address = numbered_address(line[label.end():] if label else line, labelled=bool(label))
        # A labelled road without a house number can contradict a header,
        # never supply an address of its own.
        # A separate office might be the broker. It can cause an ambiguity
        # but cannot provide the proposed location of the advertised shop.
        subject = label or re.match(OFFICE_ADDRESS, line, re.I)
        if subject and not address:
            name_only = re.sub(r",\s*(?:гр\.?\s*|град\s+)?софия\.?$", "", line[subject.end():], flags=re.I)
            name = NAMED.fullmatch(name_only)
            if ROAD_ONLY.fullmatch(name_only) or (name and re.search("[а-яa-z]", name[1] or name[2], re.I)):
                named_roads.add(slugify(name_only))
            elif explicit:
                unresolved_address = True
        elif explicit and not address:
            unresolved_address = True
        if address:
            mentioned.add(address)
            if label or (line == single and not commercial):
                addresses.add(address)
        if line == single or re.match(r"(?:сграда(?:та)?|имотът|обектът) с |идентификатор на сградата", line, re.I):
            if found := BUILDING.fullmatch(line):
                buildings.add(found[1])
    # A second, less clearly scoped number must never resolve a conflict.
    conflict = (len(mentioned | addresses) > 1 or len(formal_ids) > 1
                or (addresses and len(re.findall(STREET + r"[^;!\n]{1,70}?№", text, re.I)) > 1)
                or (buildings and len(set(re.findall(r"68134(?:\.\d+){3,4}", text))) > 1))
    generic = False
    for item in structured(doc):
        if item.get("@type") in ("Organization", "RealEstateAgent"):
            generic |= bool(item.get("address"))
            continue
        if item.get("@type") == "Offer":
            if item.get("url", url) != url:
                continue
            item = item.get("itemOffered")
        if not isinstance(item, dict) or item.get("url") != url:
            continue
        # The portal's commercial Product/seller metadata does not establish
        # a property address. Keep legacy residential evidence in its market.
        allowed = ("House", "Residence", "Accommodation") if slug in ("kashta", "vila") else (
            ("Apartment", "Residence", "Accommodation") if slug.endswith("-apartament") else ())
        if item.get("@type") not in allowed:
            continue
        addr = item.get("address")
        if isinstance(addr, dict):
            if str(addr.get("addressLocality", "София")).strip().casefold() not in ("софия", "sofia"):
                continue
            if isinstance(addr.get("streetAddress"), str):
                address = numbered_address(addr["streetAddress"])
                if address:
                    addresses.add(address)
        geo = item.get("geo")
        if isinstance(geo, dict):
            try:
                lat, lng = float(geo["latitude"]), float(geo["longitude"])
            except (KeyError, TypeError, ValueError, OverflowError):
                continue
            if math.isfinite(lat) and math.isfinite(lng) and 42.55 < lat < 42.86 and 23.1 < lng < 23.65:
                points.add((lng, lat))
    if addresses or named_roads:
        named_roads.update(slugify(address.split(" №")[0]) for address in addresses)
        if road:
            named_roads.add(road[1] + "-" + road[2])
        if len(named_roads) > 1:
            conflict = True
        # A second prose mention or URL clue cannot silently choose
        # between two different numbers or two different roads.
        for address in addresses:
            if re.search(STREET + r"[^;!\n]{1,70}?№", text, re.I) and address not in mentioned:
                conflict = True
    if (addresses or buildings or points) and WITHDRAWN.search(text):
        conflict = True
    hint = bool(re.search(r"-(?:ul|bul|bl|pl)-", urlsplit(url).path) or re.search(STREET, heading + " " + text, re.I))
    result = {"rule": RULE, "street_hint": hint, "generic": generic}
    if commercial:
        # A visible contradiction in a partial panel must not be erased by
        # the stricter rule for supplying an address or building number.
        if not text and visible and (addresses or primary_road or road) and (
                ADDRESS_CONTEXT.search(visible) or _FULL_ID.search(visible) or WITHDRAWN.search(visible)
                or re.search(STREET + r"[^;!\n]{1,70}?№", visible, re.I)):
            return dict(result, category="conflict", road_check="address_conflict")
        # A conflicting or ambiguous primary heading must not disappear
        # just because it would be ineligible for public display.
        # Include sibling fields and loose text, even when the first field
        # already yielded a valid number. Never use these tokens as a clue.
        markers = re.findall(r"(?<!\w)" + STREET, heading, re.I)
        if len(markers) > 1 or (markers and not (primary_road or numbered_primary) and
                               (road or buildings or addresses)):
            return dict(result, category="conflict", road_check="header_conflict")
    if commercial and (buildings or addresses):
        # A partial address, another office or an unassigned number may
        # disqualify an ID. None supplies the missing street or number.
        if (unresolved_address or mentioned - addresses or
                (named_roads and not (primary_road or addresses))):
            return dict(result, category="conflict", road_check="address_conflict")
        if conflict or (buildings and road and not addresses and not street_label(locations[0], url)):
            return dict(result, category="conflict", road_check="header_conflict")
        if buildings and primary_road and not road:
            # Private veto only. SQL checks this against the registered
            # address and never adds it to the public commercial fields.
            result["review_road"] = primary_road
    if conflict or max(map(len, (addresses, buildings, points))) > 1:
        return dict(result, category="conflict")
    if buildings:
        result["building"] = buildings.pop()
    if addresses:
        result["address"] = addresses.pop()
    if points:
        result["point"] = points.pop()
    return dict(result, category=next((k for k in ("building", "address", "point") if k in result),
                                      "street" if hint else "generic" if generic else "missing"))


def evidence(body, url):
    doc = etree.HTML(body.encode("utf-8"), parser=etree.HTMLParser(encoding="utf-8", no_network=True))
    if doc is None or not doc.xpath('//*[@class="obTitle"]//h1'):
        raise ValueError("unexpected property page")
    return property_evidence(doc, url)
