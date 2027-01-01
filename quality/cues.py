"""Offline screening of optional commercial details. No publication or geocoding.

Only a complete assertion about one offered unit yields a review candidate.
Mentions measure how much text needs human reading. They are never assertions.
"""
from collections import defaultdict
from decimal import Decimal
import re
import unicodedata

from address import street

MENTIONS = {
    "street": r"\b(?:ул\.|улица\b|бул\.|булевард\b|пл\.|площад\b)",
    "frontage_m": r"\bлице(?:то)?\b",
    "window_m": r"\bвитрин",
    "height_m": r"\bвисочин",
    "usable_sqm": r"\b(?:чиста|нетна|полезна|използваема) (?:търговска )?площ",
    "deposit_rents": r"\bдепозит",
    "maintenance_eur_sqm_month": r"поддръжк|такса (?:за )?(?:обслужване|управление)",
    "power_kw": r"\b(?:мощност|киловат|квт|kw)\b",
    "lease_months": r"(?:срок|договор).{0,30}(?:месец|годин)",
    "parking": r"\b(?:паркира|парком|паркинг)",
    "status": r"\b(?:статут|предназначение)",
}
RISK = re.compile(
    r"агенци|контакт|посредник|съсед|\bдруг|пример|алтернатив|вариант|възможн|"
    r"\b(?:без|не|ако|около|над|до|под|между|срещу|или|при|отсреща|ориентир|метро|близост)\b|"
    r"брокер|комисион|предиш|отделен|стара цен|оглед|паркомясто|втори|втора|няколко|допълнител|[?~≈]")
NUMBER = r"([1-9][0-9]{0,3}(?:[.,][0-9]{1,2})?|0[.,][0-9]{1,2})"
UNIT_M = r" *(?:м\.?|метра|m)"
UNIT_SQM = r" *(?:м[²2]|m[²2]|кв\.? ?м\.?|квадратни метра)"
IS = r"(?: *[–:-] *| е | от | )"
FIELDS = {
    "frontage_m": (r"(?:лице|лице към улица|улично лице)" + IS + NUMBER + UNIT_M, 200),
    "window_m": (r"(?:витрина|дължина на витрината)" + IS + NUMBER + UNIT_M, 200),
    "height_m": (r"(?:светла )?височина" + IS + NUMBER + UNIT_M, 50),
    "usable_sqm": (r"(?:чиста|нетна|полезна|използваема) площ" + IS + NUMBER + UNIT_SQM, 9999),
    "power_kw": (r"(?:електрическа |инсталирана )?мощност" + IS + NUMBER + r" *(?:kw|квт)", 9999),
    "deposit_rents": (r"депозит(?: в размер на| от| *[:–-])? (един|два|три|[1-9]|1[0-2])"
                      r" (?:месеч(?:ен|ни) )?наем[аи]?", 12),
    "maintenance_eur_sqm_month": (r"такса (?:за )?поддръжка" + IS + NUMBER
                                  + r" *(?:€|евро|eur) *(?:/|на )" + UNIT_SQM + r" *(?:/месец|на месец|месечно)", 50),
    "lease_months": (r"срок на (?:договор[а]?|наем[а]?)" + IS + r"([1-9][0-9]{0,2}) месеца", 240),
}
# Streets must be explicitly assigned to this property. The name is never
# completed from a nearby stop, partial text, a number, or an agency address.
_ON_STREET = re.compile(
    r"(?:адрес на (?:имота|обекта|помещението|магазина|склада|заведението) *: *|"
    r"(?:имотът|обектът|магазинът|помещението|заведението|складът|офисът) "
    r"(?:е|се намира|е разположен[о]?) на )"
    r'((?:ул\.|улица|бул\.|булевард|пл\.|площад) *["„“«][а-яa-z .\-]{2,65}["“”»])')
_NUMERALS = {"един": "1", "два": "2", "три": "3"}


def normal(text):
    return " ".join(unicodedata.normalize("NFC", text).casefold().split())


def mentions(text):
    text = normal(text)
    return sorted(k for k, pattern in MENTIONS.items() if re.search(pattern, text))


def screen(text, *, market, area):
    if not text or len(text) > 20000:
        return {}
    cleaned = normal(text)
    # A full stop after a unit may be an abbreviation, not the end of
    # the measurement. Check the continuation before splitting clauses.
    if (re.search(r"пример|предишн|съсед|вече не|не важи|вариант [0-9]|стар[аи] (?:информаци|цена|оферт)|"
                  r"\b(?:два|две|три|четири|няколко|[2-9]) (?:обекта|офиса|магазина|помещения|склада)", cleaned)
            or re.search(r"[.!;]\s*(?:[-+×–—/]|[xх]\s*\d|приблизително|около|след реконструк|за втор|"
                         r"(?:на|до|ако|и|при|или|вместо|между|само)\b)", cleaned)):
        return {}
    values = defaultdict(set)
    # Punctuation is part of Bulgarian abbreviations and decimal numbers.
    # Split on paragraphs, bullets, semicolons and complete sentence ends.
    previous_scope = False
    for part in re.split(r"[\n;!•]|(?<!ул)(?<!пл)(?<!кв)\.(?=\s|$)", text.casefold()):
        part = normal(part).strip(" -*")
        if not part:
            continue
        inherited, previous_scope = previous_scope, bool(RISK.search(part))
        if inherited or previous_scope:
            continue
        address = _ON_STREET.fullmatch(part)
        if address and (name := street(address[1])):
            values["street"].add(" ".join(name))
        for field, (pattern, maximum) in FIELDS.items():
            if market != "rent" and field in ("deposit_rents", "lease_months"):
                continue
            if not (m := re.fullmatch(pattern, part)):
                continue
            number = Decimal(_NUMERALS.get(m[1], m[1]).replace(",", "."))
            if field == "usable_sqm" and (not area or number > Decimal(area)):
                continue
            if 0 < number <= maximum:
                values[field].add(str(number.normalize()) if number % 1 else str(int(number)))
    # A second mention is not a second vote for the same property. Withhold
    # even a single parseable claim if a different value could be present.
    result = {}
    for field, answers in values.items():
        pattern = r"\bмощност\b" if field == "power_kw" else MENTIONS[field]
        if len(answers) != 1 or len(re.findall(pattern, cleaned)) != 1:
            result[field] = {"status": "ambiguous"}
        else:
            result[field] = {"status": "review", "value": next(iter(answers))}
    return result
