"""Portal-specific field visibility and map identity, all on invented pages."""
from collections import Counter

import scrape_address as address
import scrape_imoti as imoti
import scrape_bgproperties as bg
from review.stress import address_floor, bg_info, home_floor, card_suffix

ADDRESS = address.ROOT + "/sofia-test-offer100"
HEADER = f'<link rel="canonical" href="{ADDRESS}"><h1>Test</h1>'
WIDGET = '<map-offer :lat="42.70" :lng="23.32"></map-offer>'
MAP = "https://www.google.com/maps?q=42.70,23.32"
FRAME = f'<iframe data-src="{MAP}&z=14"></iframe>'


def imoti_level(body):
    row = {"offer_id": 321}
    doc = ('<h2 class="breadcrumbs-custom-title2">ID: 321 имот</h2>'
           '<table><tr class="list-terms-inline"><td>Населено място</td><td>София</td></tr>'
           f'<tr class="list-terms-inline"><td>Етаж</td><td>{body}</td></tr></table>')
    imoti.enrich(row, doc)
    return row.get("floor")


def map_coords(body, portal):
    try:
        if portal == "address":
            lat, lng, _ = address.detail_page(body, ADDRESS)
        else:
            row = bg_info("", detail=body)
            lat, lng = row["lat"], row["lng"]
    except ValueError:
        return None
    return (lat, lng) if lat is not None or lng is not None else None


def checks():
    for style, visible in (
        ("opacity:0", False), ("opacity:-.2", False), ("visibility:collapse", False),
        ("display:/*disabled*/none", False), ("visibility:hidden ! important", False),
        ("content-visibility:hidden", False), ("opacity:0.1", True), ("display:inline", True),
        ("visibility:visible", True),
    ):
        tag = f'<span style="{style}">{{}}</span>'
        yield "address_floor", address_floor("<dt>Етаж</dt><dd>" + tag.format("2") + "</dd>"), 2 if visible else None
        yield "bg_floor", bg_info("", size="Area: 90 m² " + tag.format("Groundfloor"))["floor"], 0 if visible else None
        vat = bg_info(tag.format(" (without VAT)"))["vat"]
        yield "bg_vat", None if vat == "unknown" else vat, "excluded" if visible else None
        yield "home_floor", home_floor("Floor " + tag.format("2")), 2 if visible else None
        yield "imoti_floor", imoti_level(tag.format("2")), 2 if visible else None
        yield "imot_floor", card_suffix(tag.format("Партер от 3")), 0 if visible else None
        for portal in ("address", "bg"):
            html = HEADER + tag.format(WIDGET) if portal == "address" else tag.format(FRAME)
            yield portal + "_pin", map_coords(html, portal), (42.70, 23.32) if visible else None

    for markup, supported in (
        (HEADER + WIDGET, True), (WIDGET, False), (HEADER.replace("100", "110") + WIDGET, False),
        (HEADER + '<template>' + WIDGET + '</template>', False),
        (HEADER + '<div aria-hidden="TRUE">' + WIDGET + '</div>', False),
        (HEADER + '<div class="invisible">' + WIDGET + '</div>', False),
        (HEADER + WIDGET + WIDGET, False),
    ):
        yield "address_scope", map_coords(markup, "address"), (42.70, 23.32) if supported else None
    other = "https://www.google.com/maps?q=42.71,23.33"
    for markup, supported in (
        (FRAME, True), (FRAME.replace("data-src", "src"), True),
        (f'<iframe data-src="{MAP}" src="about:blank"></iframe>', True),
        (f'<iframe data-src="{MAP}" src="{MAP}"></iframe>', True),
        (f'<iframe data-src="{MAP}" src="{other}"></iframe>', False),
        (FRAME.replace("&z=", "&q=42.71,23.33&z="), False),
        (FRAME.replace("&z=", "&ll=42.71,23.33&z="), False),
        (FRAME.replace("iframe", "input"), False), (FRAME.replace("iframe", "a"), False),
        (f'<template>{FRAME}</template>', False), (f'<div class="invisible">{FRAME}</div>', False),
        (FRAME + FRAME, False),
    ):
        yield "bg_scope", map_coords(markup, "bg"), (42.70, 23.32) if supported else None

    for level, supported in (("2", True), ("2</span> – <span>3", False),
                              ('2</span> или <b>3</b><span>', False)):
        extra = ('<div class="characteristic"><span class="label">Floor</span>'
                 f'<span class="value">{level}</span></div>')
        yield "bg_level", bg_info("", detail=extra)["floor"], 2 if supported else None

    url = bg.ROOT + "/Shops_in_Bulgaria/AD100BG_Shop_for_rent_in_Sofia.html"
    for markup, supported in (
        (f'<link rel="canonical" href="{url}"><h1>Test</h1>', True),
        (f'<link rel="canonical" href="{url}"><link rel="canonical" href="different"><h1>Test</h1>', False),
        (f'<link rel="canonical" href="{url}"><h1 hidden>Test</h1>', False),
    ):
        row = bg_info("")
        try:
            bg.enrich(row, markup + FRAME)
        except ValueError:
            pass
        yield "bg_identity", row.get("lat"), 42.70 if supported else None


def evaluate():
    counts = Counter()
    for family, actual, expected in checks():
        if expected is None:
            mark = "TN" if actual is None else "FP"
        else:
            mark = "FN" if actual is None else "TP" if actual == expected and type(actual) is type(expected) else "wrong"
        counts[family + "_" + mark] += 1
    return dict(sorted(counts.items()))
