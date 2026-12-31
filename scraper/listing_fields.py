"""Small parsers for property fields. Never search an entire page for a value."""
import re
import unicodedata


_INVISIBLE = re.compile(
    r"(?:^|;)\s*(?:display\s*:\s*none|(?:content-)?visibility\s*:\s*(?:hidden|collapse)|"
    # Negative opacity is clamped to zero. Accept signed zero and exponents.
    r"opacity\s*:\s*(?:\+?(?:0+(?:\.0*)?|\.0+)|-(?:\d+(?:\.\d*)?|\.\d+))"
    r"(?:e[+-]?\d+)?%?)\s*(?:!\s*important\s*)?(?:;|$)", re.I)


def hidden_style(style):
    """Check declared inline visibility, without executing CSS or scripts."""
    return bool(_INVISIBLE.search(re.sub(r"/\*.*?\*/", "", style, flags=re.S)))


def clean(value):
    return " ".join(unicodedata.normalize("NFC", value).casefold().split())


# Ground (0), basement (-1) and first (1) are distinct advertised levels.
# A description of a building, half level or range has no single floor.
_LEVELS = {"партер": 0, "партерен": 0, "ground floor": 0, "groundfloor": 0,
           "сутерен": -1, "мазе": -1, "basement": -1}
_FLOOR = re.compile(
    r"(?P<level>партер(?:ен)?|ground ?floor|сутерен|мазе|basement|-?(?:0|[1-9][0-9]?)"
    r"(?:-?(?:ви|ри|ти|ми|и))?)(?: (?:етаж|ет\.))?(?: (?:от|of) (?P<total>[1-9][0-9]{0,2}))?\.?$")


def floor_value(value):
    """For the complete value of one labelled floor, never a numeric prefix."""
    if not isinstance(value, str) or not (m := _FLOOR.fullmatch(clean(value))):
        return None
    raw = m["level"]
    level = _LEVELS[raw] if raw in _LEVELS else int(re.match(r"-?\d+", raw)[0])
    if raw.startswith("-0") or (level <= 0 and raw not in _LEVELS and raw != str(level)):
        return None
    if m["total"] and level > int(m["total"]):
        return None
    return level


def storeys(value):
    """Building count from a single complete floor label, never a unit level."""
    if floor_value(value) is not None:
        total = _FLOOR.fullmatch(clean(value))["total"]
        if total and int(total) <= 99:
            return int(total)
    return None


# These describe the advertiser's treatment. "Not charged" does not mean
# either "included" or "plus VAT" and never changes the legacy VAT field.
VAT_LABELS = {
    "цената е с ддс": "included",
    "цената е с включен ддс": "included",
    "цената е с включено ддс": "included",
    "цената е без ддс": "excluded",
    "цената е без включен ддс": "excluded",
    "цената е без включено ддс": "excluded",
    "не се начислява ддс": "not_charged",
    "ддс не се начислява": "not_charged",
}


def vat_value(value):
    return VAT_LABELS.get(clean(value).rstrip(".")) if isinstance(value, str) else None
