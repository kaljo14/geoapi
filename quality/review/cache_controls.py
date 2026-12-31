"""Address detail cache fallbacks, using synthetic pages and local temp files."""
from collections import Counter
import json
import os
from pathlib import Path
from tempfile import TemporaryDirectory
import time

import scrape_address as address


def item(**extra):
    return dict(dict(id=112, operation_id=2, location_id=4451, currency="€", is_active=1, price_hidden=0,
                     url="/sofia-test-offer112", estateTypeLabel="Офис", price=880, square=70,
                     quarter={"translated": {"name": "Център"}}, latitude=42.69, longitude=23.31), **extra)


def lookup(cache, record, level, *, photos=None):
    row = address.adapt(record, "2026-03-10T12:00:00Z")

    def page(url):
        if level is None:
            raise ValueError("optional detail unavailable")
        return (f'<link rel="canonical" href="{url}"><h1>Test</h1>'
                f'<dt>Етаж</dt><dd>{level}</dd><map-offer :lat="42.70" :lng="23.32"></map-offer>')

    value = address.enrich_floor(row, record, page, cache, photos)
    if (row.lat, row.lng, row.geo_source) != (value.lat, value.lng, value.geo_source):
        raise AssertionError("an optional detail changed the search pin")
    return value.floor


def checks():
    with TemporaryDirectory() as parent:
        blocked = Path(parent) / "not-a-directory"
        blocked.touch()
        for level, expected in (("2", 2), ("Партер", 0), ("3 от 6", 3), ("2-ри от 6", 2),
                                ("2/3", None), (None, None)):
            yield "no_write", lookup(blocked, item(), level), expected

    for damage in ("intact", "past", "future", "parse", "boolean", "range", "changed", "different_ad"):
        with TemporaryDirectory() as parent:
            cache = Path(parent)
            if lookup(cache, item(), "2") != 2:
                raise ValueError("could not initialize the control entry")
            path, = list(cache.iterdir())
            if damage in ("past", "future"):
                t = time.time() + (90000 if damage == "future" else -90000)
                os.utime(path, (t, t))
            elif damage == "parse":
                path.write_text("{")
            elif damage in ("boolean", "range"):
                path.write_text(json.dumps({"floor": True if damage == "boolean" else 222, "photos": []}))
            record = item(price=990) if damage == "changed" else item()
            if damage == "different_ad":
                record = item(url="/sofia-test-offer113")
            expected = 2 if damage == "intact" else None
            yield "stale", lookup(cache, record, "6" if damage == "different_ad" else None), expected

    with TemporaryDirectory() as parent:
        for i, level in enumerate(("1", "Партер", "2")):
            yield "readable", lookup(Path(parent) / str(i), item(), level), (1, 0, 2)[i]


def evaluate():
    counts = Counter()
    for family, value, expected in checks():
        if expected is None:
            mark = "TN" if value is None else "FP"
        else:
            mark = "FN" if value is None else "TP" if value == expected and type(value) is int else "wrong"
        counts[family + "_" + mark] += 1
    return dict(sorted(counts.items()))
