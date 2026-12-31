"""Independent commercial floor and map controls for five portals.

All HTML is invented. Run from the backend using the scraper environment and
Python -B, optionally with --revision 18a1934. evaluate() also works with a
preloaded set of parser modules. Cases overlap other visibility checks.
"""
import argparse
from collections import Counter
import json
from pathlib import Path
import subprocess
import sys
import types

STAMP = "2026-01-02T03:04:05+00:00"
POINT = (42.6, 23.3)
WIDGET = '<map-offer :lat="42.6" :lng="23.3"></map-offer>'
FRAME = '<iframe src="https://www.google.com/maps?q=42.6,23.3"></iframe>'
A_PATH = "/sample-offer17777"
B_PATH = "/Shops_in_Bulgaria/AD17777BG_Shop_for_rent_in_Sofia.html"


def canonical(url):
    return f'<link rel="canonical" href="{url}"><h1>Test</h1>'


def bg_detail(body, include_identity=True):
    import scrape_bgproperties as bg
    url = bg.ROOT + B_PATH
    row = dict(url=url, offer_id=17777, floor=None, geo_source="none", lat=None, lng=None)
    bg.enrich(row, (canonical(url) if include_identity else "") + body)
    return row


def level(portal, wrapper):
    from bs4 import BeautifulSoup
    from lxml import html
    import scrape_address as address
    import scrape_bgproperties as bg
    import scrape_imoti as imoti
    import scrape_home2u as home
    import scrape_imot as imot

    value = wrapper.format("2")
    if portal == "address":
        url = address.ROOT + A_PATH
        body = canonical(url) + f"<dl><dt>Етаж</dt><dd>{value}</dd></dl>"
        return address.detail_page(body, url)[2]
    if portal == "bgdetail":
        return bg_detail('<div class="characteristic"><span class="label">Floor</span>'
                         f'<span class="value">{value}</span></div>')["floor"]
    if portal == "bgcard":
        body = (f'<div class="sample" data-preference-prop-id="17777"><a class="title" '
                f'href="{bg.ROOT + B_PATH}">Shop</a><span class="location">Sofia, Quarter Test</span>'
                f'<span class="type">Shop</span><span class="size">Area: 70 m² | Floor: {value}</span>'
                '<div class="property-prices"><span class="regular-price">€ 900/month</span></div></div>')
        card = BeautifulSoup(body, "lxml").select_one(".sample")
        return bg.parse_rent(card, STAMP)["floor"]
    if portal == "imoti":
        row = dict(offer_id=17777, floor=None)
        body = ('<h2 class="breadcrumbs-custom-title2">ID: 17777 Магазин</h2><table>'
                '<tr class="list-terms-inline"><td>Населено място</td><td>София</td></tr>'
                f'<tr class="list-terms-inline"><td>Етаж</td><td>{value}</td></tr></table>')
        imoti.enrich(row, body)
        return row["floor"]
    if portal == "home":
        body = ('<article class="card-property"><div class="card-property__gallery">'
                f'<a href="{home.BASE}property/offline/"></a></div>'
                '<div class="card-property__body-meta">Test | Sofia</div>'
                '<div class="card-property__body-price"><strong>€ 900</strong></div>'
                f'<div class="card-property__body-details">Area 70 m2 Floor {value}</div>'
                '<div class="js-follow" data-post-id="17777"></div></article>')
        card = BeautifulSoup(body, "lxml").article
        return next(home.parse_cards([card], "Магазин", STAMP))["floor"]
    if portal == "imot":
        serial = "2m" + "7"*15
        value = wrapper.format("2-ри ет.")
        body = (f'<div id="adv{serial}"><a class="title" href="//www.imot.bg/obiava-{serial}'
                '-dava-pod-naem-magazin-grad-sofiya-tsentar">Дава под Наем МАГАЗИН'
                '<location>Център</location></a><div class="price">900 EUR</div>'
                f'<div class="info">70 кв.м, {value}, витрина</div></div>')
        return imot.card(html.fromstring(body))["floor"]
    raise ValueError("unexpected test portal")


def point(portal, body, include_identity=True):
    import scrape_address as address
    try:
        if portal == "address":
            url = address.ROOT + A_PATH
            lat, lng, _ = address.detail_page((canonical(url) if include_identity else "") + body, url)
        else:
            row = bg_detail(body, include_identity)
            lat, lng = row["lat"], row["lng"]
    except (ValueError, KeyError):
        # Rejection and abstention both keep a pin off the listing. This test
        # makes no claim that a complete scan would survive a malformed page.
        return None
    return None if (lat, lng) == (None, None) else (lat, lng)


def checks():
    for portal in ("address", "bgdetail", "bgcard", "imoti", "home", "imot"):
        for wrapper, expected in (
            ("{}", 2), ('<span style="opacity:0.4">{}</span>', 2),
            ("<span hidden>{}</span>", None), ('<span aria-hidden=" TRUE ">{}</span>', None),
            ('<span style="opacity:+0e2">{}</span>', None),
            ('<span style="display:/**/none ! important">{}</span>', None),
            ('<span class="agency-card">{}</span>', None), ("<!--{}-->", None),
        ):
            yield portal + "_floor", level(portal, wrapper), expected

    for portal, widget in (("address", WIDGET), ("bg", FRAME)):
        for wrap, expected in (
            ("{}", POINT), ("<div hidden>{}</div>", None),
            ('<div style="opacity:-0.01">{}</div>', None), ("<template>{}</template>", None),
            ('<aside class="contacts">{}</aside>', None), ("<noscript>{}</noscript>", None),
            ("{}{}", None), ('<div style="content-visibility:hidden">{}</div>', None),
        ):
            yield portal + "_map", point(portal, wrap.format(widget, widget.replace("23.3", "23.4"))), expected
        yield portal + "_map", point(portal, widget, False), None
    yield "bg_map", point("bg", FRAME.replace("23.3", "23.3&amp;q=42.7,23.4")), None
    extra = '<iframe data-src="https://www.google.com/maps?q=42.7,23.4" '
    yield "bg_map", point("bg", FRAME.replace("<iframe ", extra)), None
    yield "address_map", point("address", WIDGET.replace(' :lng="23.3"', "")), None
    paired = WIDGET.replace(':lat="42.6"', ':lat="42.6" lat="42.7"')
    yield "address_map", point("address", paired), None


def evaluate():
    tally = Counter()
    for family, value, expected in checks():
        if expected is None:
            tag = "TN" if value is None else "FP"
        elif value is None:
            tag = "FN"
        else:
            tag = "TP" if value == expected and type(value) is type(expected) else "wrong"
        tally[family + "_" + tag] += 1
    if sum(tally.values()) != 70:
        raise ValueError("unexpected number of controls")
    return dict(sorted(tally.items()))


def install(root, revision):
    sys.path.insert(0, str(root / "scraper"))
    if revision == "work":
        return
    for name in ("recovery", "listing_fields", "commercial_detail", "scrape_address",
                 "scrape_bgproperties", "scrape_imoti", "scrape_home2u", "scrape_imot"):
        path = f"scraper/{name}.py"
        code = subprocess.check_output(["git", "show", f"{revision}:{path}"], cwd=root)
        module = types.ModuleType(name)
        module.__file__ = str(root / path)
        sys.modules[name] = module
        exec(compile(code, module.__file__, "exec"), vars(module))


def offline(event, args):
    if event.startswith("socket."):
        raise RuntimeError("no network in synthetic checks")


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--root", type=Path, default=Path.cwd(), help="Backend checkout")
    cli.add_argument("--revision", choices=("work", "18a1934"), default="work")
    args = cli.parse_args()
    sys.addaudithook(offline)
    install(args.root.resolve(), args.revision)
    detail = evaluate()
    totals = Counter()
    for label, count in detail.items():
        totals[label.rsplit("_", 1)[1]] += count
    print(json.dumps({"revision": args.revision, "totals": totals, "cases": detail}, sort_keys=True))
