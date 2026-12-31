"""Offline portal simulation. Run from the backend root with unittest discovery."""
import html
import json
from pathlib import Path
import unittest

import httpx
import scrape_address as a

TIME = "2026-04-03T10:00:00Z"
FIXTURES = Path(__file__).resolve().parents[1] / "testdata" / "address"


def item(i):
    return dict(id=i, operation_id=2, location_id=4451, currency="€", is_active=1, price_hidden=0,
                url=f"/sofia-test-offer{i}", estateTypeLabel="Офис",
                quarter={"translated": {"name": 'Център & "Тест"'}},
                price=880.75, square="64.25", latitude=42.69, longitude=23.31)


def page(number, rows, last=2, total=4):
    data = dict(current_page=number, last_page=last, total=total, data=rows)
    return '<results :offers-object="' + html.escape(json.dumps(data, ensure_ascii=False)) + '"></results>'


def pages():
    return {
        a.SEARCH + "&page=1": page(1, [item(101), dict(item(102), latitude=None, longitude=None)]),
        a.SEARCH + "&page=2": page(2, [dict(item(103), price=None, latitude=None, longitude=None),
                                     dict(item(104), url=item(101)["url"])]),
        a.ROOT + "/sofia-test-offer102": '<link rel="canonical" href="/sofia-test-offer102"><h1>Офис</h1>'
                                          '<map-offer :lat="42.70" :lng="23.32"></map-offer>'
                                          '<dt>Етаж</dt><dd>Партер</dd>',
        a.ROOT + "/sofia-test-offer103": '<link rel="canonical" href="/sofia-test-offer103"><h1>Офис</h1>',
    }


def simulate(site, delays, robots="User-agent: *\nAllow: /"):
    def respond(request):
        if request.url.path == "/robots.txt":
            return httpx.Response(200, text=robots)
        body = site[str(request.url)]
        if isinstance(body, list):
            body = body.pop(0)
        if isinstance(body, Exception):
            raise body
        if isinstance(body, httpx.Response):
            return body
        return httpx.Response(200, html=body)
    with httpx.Client(transport=httpx.MockTransport(respond)) as client:
        return a.collect(a.Reader(client, delays.append).fetch, TIME)


class CollectorTests(unittest.TestCase):
    def test_roundtrip(self):
        delays = []
        scan = simulate(pages(), delays)
        self.assertEqual(delays, [2] * 4)
        self.assertEqual(scan, list(map(json.loads, (FIXTURES / "baseline.jsonl").read_text().splitlines())))
        self.assertEqual(scan[2]["floor"], 0)
        self.assertEqual(scan[2]["geo_source"], "listing_page")
        self.assertEqual(scan[3]["geo_source"], "none")
        self.assertIsNone(scan[3]["price_eur"])

    def test_live_markup(self):
        site = pages()
        site[a.SEARCH + "&page=1"] += '<script src="/cdn-cgi/challenge-platform/scripts/jsd/main.js"></script>'
        self.assertEqual(len(simulate(site, [])), 5)
        detail = '<link rel="canonical" href="/sofia-test-offer101"><h1>Офис</h1><p> Етаж: <span> Партер </span></p>'
        self.assertEqual(a.detail_page(detail, a.ROOT + "/sofia-test-offer101"), (None, None, 0))
        self.assertIsNone(a.adapt(dict(item(101), price_hidden=1), TIME).price_eur)
        for body in ('<form id="challenge-form"></form>', httpx.Response(200, html="ok", headers={"cf-mitigated":"challenge"})):
            site[a.SEARCH + "&page=1"] = body
            with self.assertRaisesRegex(ValueError, "challenge page"):
                simulate(site, [])

    def test_bad_rows(self):
        for change in (dict(operation_id=1), dict(location_id=1), dict(is_active=0),
                       dict(id=None), dict(url="https://example.org/offer101"),
                       dict(price=-4), dict(square=0), dict(currency="USD"),
                       dict(latitude=23, longitude=42), dict(longitude=None)):
            with self.subTest(change=change), self.assertRaises((ValueError, TypeError)):
                a.adapt(dict(item(101), **change), TIME)

    def test_partial(self):
        for response in (page(1, [item(103), item(104)]), page(2, []), page(2, [item(103)]),
                         page(2, [item(101), item(104)]), page(2, [item(103)], total=3),
                         "<html>broken", "<title>Just a moment</title>", httpx.Response(403),
                         httpx.Response(302), [httpx.ReadTimeout("timeout")] * 3):
            site = pages()
            site[a.SEARCH + "&page=2"] = response
            with self.subTest(response=response), self.assertRaises(ValueError):
                simulate(site, [])

    def test_detail_and_robots(self):
        for body in ("<html>bad", httpx.Response(404), '<map-offer :lat="42" :lng="23">'):
            site = pages()
            site[a.ROOT + "/sofia-test-offer102"] = body
            with self.assertRaises(ValueError):
                simulate(site, [])
        with self.assertRaises(ValueError):
            simulate(pages(), [], "User-agent: *\nDisallow: /rent")

    def test_map_without_identity_is_not_an_address(self):
        body = '<map-offer :lat="42.70" :lng="23.32"></map-offer><dt>Етаж</dt><dd>Партер</dd>'
        url = a.ROOT + "/sofia-test-offer102"
        self.assertEqual(a.detail_page(body, url), (None, None, None))
        header = f'<link rel="canonical" href="{url}"><h1>Офис</h1>'
        for attr in ('style="opacity:0"', 'style="content-visibility:hidden"', 'aria-hidden=" TRUE "'):
            self.assertEqual(a.detail_page(header + f'<section {attr}>{body}</section>', url), (None, None, None))
        with self.assertRaises(ValueError):
            a.detail_page(header + body.replace(":lat", 'data-offer-id="123" :lat'), url)
        for conflict in ('lat="42.60"', 'v-bind:lng="23.33"', ':latitude="42.71"',
                         'data-longitude="23.01"', 'v-bind:lat="oldLatitude"', 'v-bind="marker"'):
            markup = header + body.replace(":lat", conflict + " :lat")
            self.assertEqual(a.detail_page(markup, url), (None, None, 0))
        markup = header + body.replace(":lat", 'lat="42.7" v-bind:lng="23.320" :lat')
        self.assertEqual(a.detail_page(markup, url), (42.7, 23.32, 0))

    def test_retry(self):
        site = pages()
        key = a.SEARCH + "&page=1"
        site[key] = [httpx.Response(429, headers={"Retry-After": "9"}), site[key]]
        delays = []
        simulate(site, delays)
        self.assertIn(9, delays)

class PinnedFloorTests(unittest.TestCase):
    def test_optional_details_keep_pin_and_cache_floor(self):
        from tempfile import TemporaryDirectory
        with TemporaryDirectory() as directory:
            cache = Path(directory)
            row = a.adapt(item(101), TIME)
            def fetch(url):
                return (f'<link rel="canonical" href="{url}"><h1>Офис</h1>'
                        '<map-offer :lat="42.70" :lng="23.32"></map-offer><dt>Етаж</dt><dd>Партер</dd>')
            enriched = a.enrich_floor(row, item(101), fetch, cache)
            self.assertEqual((enriched.lat, enriched.lng, enriched.floor), (42.69, 23.31, 0))
            self.assertEqual(a.enrich_floor(row, item(101), self.fail, cache), enriched)
            self.assertEqual(a.enrich_floor(row, dict(item(101), updated_at="new"), lambda _: "", cache), row)
            for record in (dict(item(101), price=800), dict(item(101), url=item(104)["url"])):
                other = a.adapt(record, TIME)
                self.assertEqual(a.enrich_floor(other, record, lambda _: "", cache), other)
            record = dict(item(101), url=item(104)["url"])
            other = a.adapt(record, TIME)
            self.assertEqual(a.enrich_floor(other, record, self.fail, cache), other)

    def test_bad_cache_does_not_discard_successful_detail(self):
        from tempfile import TemporaryDirectory
        with TemporaryDirectory() as directory:
            cache = Path(directory) / "not-a-directory"
            cache.touch()
            row = a.adapt(item(101), TIME)
            def fetch(url):
                return (f'<link rel="canonical" href="{url}"><h1>Офис</h1>'
                        '<dt>Етаж:</dt><dd>2-ри от 6</dd>')
            self.assertEqual(a.enrich_floor(row, item(101), fetch, cache).floor, 2)
            cache.unlink()
            a.enrich_floor(row, item(101), fetch, cache)
            entry, = cache.iterdir()
            for data in ('{', '{"floor":true,"photos":[]}', '{"floor":9001,"photos":[]}'):
                entry.write_text(data)
                self.assertEqual(a.enrich_floor(row, item(101), fetch, cache).floor, 2)

    def test_reject_duplicate_and_prefix(self):
        url = a.ROOT + "/sofia-test-offer101"
        header = f'<link rel="canonical" href="{url}"><h1>Офис</h1>'
        for html in ("<dt>Етаж:</dt><dd>2/4</dd>", "<dt>Етаж</dt><dd>2 от 1</dd>",
                     "<dt>Етаж:</dt><dd>1</dd><dt>Етаж:</dt><dd>2</dd>"):
            self.assertIsNone(a.detail_page(header + html, url)[2])
