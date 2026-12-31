"""Synthetic catalogue pages only. No portal requests."""
import json
from pathlib import Path
import unittest

import scrape_bgproperties as bg

TIME = "2026-04-04T10:00:00Z"


def path(key):
    return f"/Shops_in_Bulgaria/AD{key}BG_Shop_for_rent_in_Sofia.html"


def card(key, price='400 € /month', size='45.50', cls='regular-price'):
    return f'''<div class="component-property-item" data-preference-prop-id="{key}">
    <div class="top-labels"><span class="standard-label">For rent</span></div>
    <a class="title" href="{path(key)}">Test</a>
    <span class="location">Sofia , Quarter Test</span>
    <div class="size">Area: {size} m<sup>2</sup> Groundfloor</div>
    <div class="type">Type of property: Shop</div>
    <div class="property-prices"><span class="{cls}">{price}</span>
    <span class="old-price">€ 2 000</span> (without VAT)</div></div>'''


def page(cards, total, index=0):
    url = bg.CATALOG + (str(index) if index else '') + '.html'
    return f'''<link rel="canonical" href="{url}">
    <div class="button-wrapper">{(index + 1) * 30} from {total} results</div>''' + cards


def toolbar(total):
    return (f'<div class="component-list-properties-toolbar"><div class="results">'
            f'<span class="count">{total}</span> offers found</div></div>')


def site():
    cards = (card(101, '€ 1 200 /month', cls='new-price')
             + card(102, 'from 1 090 € /month', '109.00 - 184.00')
             + card(103, 'on request /month') + card(104).replace('For rent', 'For sale'))
    pages = {bg.SEARCH: page(cards, 4)}
    for key in (101, 102, 103):
        url = bg.ROOT + path(key)
        pages[url] = f'<link rel="canonical" href="{url}"><h1>Test</h1>'
        if key == 101:
            pages[url] += '<iframe data-src="https://www.google.com/maps?q=42.67,23.31&z=14"></iframe>'
    return pages


class BulgarianPropertiesTests(unittest.TestCase):
    def test_complete(self):
        rows = bg.collect(site().__getitem__, TIME)
        self.assertEqual(len(rows), 4)
        self.assertEqual(rows[1]["price_eur"], "1200.00")
        self.assertEqual(rows[1]["floor"], 0)
        self.assertEqual(rows[1]["vat"], "excluded")
        self.assertEqual(rows[1]["lat"], 42.67)
        self.assertTrue(rows[2]["price_from"])
        self.assertEqual(rows[2]["area_max_sqm"], "184.00")
        self.assertIsNone(rows[3]["price_eur"])
        self.assertIsNone(rows[3]["lat"])
        fixture = Path(__file__).resolve().parents[1] / "testdata/bgproperties.jsonl"
        self.assertEqual(rows, list(map(json.loads, fixture.read_text().splitlines())))

    def test_broken(self):
        for old, new in [('from 4 results', 'from 99 results'), ('AD101', 'AD666'),
                         ('/month', '/day'), ('€', '$'), ('For rent', 'Unknown'),
                         ('45.50', '-1'), ('/Shops_', 'https://other.invalid/Shops_'),
                         ('prop-id="102"', 'prop-id="101"')]:
            pages = site()
            pages[bg.SEARCH] = pages[bg.SEARCH].replace(old, new)
            with self.subTest(old=old), self.assertRaises(ValueError):
                bg.collect(pages.__getitem__, TIME)
        for bad in ['<html>bad', '<title>Just a moment</title>', site()[bg.ROOT + path(101)].replace('42.67','23.67')]:
            pages = site()
            pages[bg.ROOT + path(101)] = bad
            with self.assertRaises(ValueError):
                bg.collect(pages.__getitem__, TIME)

    def test_pagination(self):
        pages = site()
        pages[bg.SEARCH] = page(''.join(card(i).replace('For rent', 'For sale') for i in range(1,31)),31)
        url = bg.CATALOG + '1.html'
        pages[url] = page(card(101),31,1)
        self.assertEqual(bg.collect(pages.__getitem__, TIME)[0]['pages'], [0,1])
        pages[url] = pages[bg.SEARCH]
        with self.assertRaises(ValueError):
            bg.collect(pages.__getitem__, TIME)

    def test_map_and_level_must_be_unambiguous(self):
        url = bg.ROOT + path(101)
        body = site()[url]
        for markup in (body.replace("&z=", "&q=42.70,23.32&z="),
                       body.replace("data-src=", 'src="https://www.google.com/maps?q=42.70,23.32" data-src='),
                       body.replace("<iframe", '<iframe style="opacity:0"'), body.replace("iframe", "a")):
            row = {"url": url}
            bg.enrich(row, markup)
            self.assertIsNone(row.get("lat"))
            self.assertIsNone(row.get("lng"))
        row = {"url": url, "floor": 2}
        bg.enrich(row, body + '<div class="characteristic"><span class="label">Floor</span>'
                  '<span class="value">2</span> – 3</div>')
        self.assertIsNone(row["floor"])

    def test_require_independent_coverage_with_missing_footer(self):
        pages = site()
        expected = bg.collect(pages.__getitem__, TIME)
        footer = '<div class="button-wrapper">30 from 4 results</div>'
        original = pages[bg.SEARCH]
        pages[bg.SEARCH] = original.replace(footer, toolbar(4))
        self.assertEqual(bg.collect(pages.__getitem__, TIME), expected)
        for invalid in ("", toolbar(0), toolbar("4+"), toolbar(4) * 2, toolbar(5),
                        toolbar(5) + footer, toolbar(4) + footer.replace("30", "29"),
                        toolbar(4) + '<link rel="next" href="index1.html">'):
            pages[bg.SEARCH] = original.replace(footer, invalid)
            with self.subTest(invalid=invalid), self.assertRaises(ValueError):
                bg.collect(pages.__getitem__, TIME)


class DetailFloorTests(unittest.TestCase):
    def test_floor_from_property_only(self):
        url = bg.ROOT + path(101)
        row = dict(url=url, floor=None)
        html = site()[url] + '<div class="characteristic"><span class="label">Floor</span><span class="value">Groundfloor of 9</span></div><div>Floor: 7</div>'
        bg.enrich(row, html)
        self.assertEqual(row["floor"], 0)


class CompleteLabelTests(unittest.TestCase):
    def test_floor_and_vat(self):
        for phrase, expected in (("Groundfloor", 0), ("Floor: 2 of 5", 2), ("Floor: 1-3", None),
                                 ("Floor: 2 + basement", None), ("storage in basement", None)):
            listing = card(123).replace("Groundfloor", phrase).replace("without VAT", "with VAT or without VAT")
            node = bg.document(listing).select_one(".component-property-item")
            row = bg.parse_rent(node, TIME)
            self.assertEqual(row["floor"], expected)
            self.assertEqual(row["vat"], "unknown")
