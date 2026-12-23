import json
import unittest
from urllib.parse import parse_qs, urlsplit

import scrape_sales as sales
from test_address import TIME, item, page
from test_bgproperties import card, page as catalogue
from test_home2u import page as home_page


class SaleTests(unittest.TestCase):
    def test_address_active_only(self):
        row = dict(item(101), operation_id=1, estateTypeLabel="Двустаен апартамент")
        inactive = dict(row, id=102, is_active=0)
        def collect(second):
            return sales.address_sales(lambda _: page(1, [row, second], 1, 2), TIME)
        manifest, offer = collect(inactive)
        self.assertEqual(manifest["pages"], [1])
        self.assertEqual((offer["transaction"], offer["period"]), ("sale", "total"))
        _, flat, house = collect(dict(inactive, is_active=1, estateTypeLabel="Къща/Вила"))
        self.assertEqual(house["property_type"], "Къща/Вила")
        for bad in (row, dict(inactive, operation_id=2), dict(inactive, location_id=1),
                    dict(inactive, is_active=1, estateTypeLabel="Офис")):
            with self.assertRaises(ValueError):
                collect(bad)

    def test_address_reported_page_size(self):
        rows = [dict(item(i), operation_id=1, estateTypeLabel="Двустаен апартамент")
                for i in range(1, 27)]
        def fetch(url):
            n = int(url.split("=")[-1])
            return page(n, rows[:24] if n == 1 else rows[24:], 2, 26).replace(
                "{", "{&quot;per_page&quot;:24,", 1)
        self.assertEqual(sales.address_sales(fetch, TIME)[0]["pages"], [24, 2])
        rows.pop(0)
        with self.assertRaisesRegex(ValueError, "page=2"):
            sales.address_sales(fetch, TIME)

    def test_address_invalid_pin_stays_unplaced(self):
        row = dict(item(101), operation_id=1, estateTypeLabel="Двустаен апартамент",
                   latitude=42.7, longitude=25.3)
        _, offer = sales.address_sales(lambda _: page(1, [row], 1, 1), TIME)
        self.assertEqual((offer["lat"], offer["lng"], offer["geo_source"]), (None, None, "none"))

    def test_address_moving_pages(self):
        rows = [dict(item(i), operation_id=1, estateTypeLabel="Двустаен апартамент")
                for i in range(1, 101)]
        def collect():
            def fetch(url):
                n = int(url.split("=")[-1])
                return page(n, rows[(n-1)*20:n*20], 5, 100)
            return sales.address_sales(fetch, TIME)
        rows[20] = rows[19]
        self.assertEqual(collect()[0]["total"], 99)
        rows[20] = dict(rows[19], price=120000)
        with self.assertRaises(ValueError):
            collect()
        rows[20:40] = rows[:20]
        with self.assertRaises(ValueError):
            collect()

    def test_catalogue_pins(self):
        data = [["42.70", "23.30", "1", "100", sales.bg.ROOT + "/1"],
                ["42.71", "25.40", "2", "100", sales.bg.ROOT + "/2"]]
        def parse():
            return sales.bg.catalogue_pins("res_text_ajax = " + json.dumps(data) + ";")
        self.assertEqual(parse(), {"1": (42.7, 23.3)})
        data[0][4] += "2"
        with self.assertRaises(ValueError):
            parse()

    def test_mixed_catalogue(self):
        flat = (card(1, "from 145 000 €", "90 - 65").replace("For rent", "For sale")
                .replace("for_rent", "for_sale").replace("Shop", "Apartment"))
        html = catalogue(flat + card(2) + card(3).replace("For rent", "For sale"), 3)
        html = html.replace("Shops_in_the_town", "Apartments_in_the_town")
        houses = catalogue(flat.replace("Apartment", "House").replace("AD1BG", "AD4BG")
                          .replace('id="1"', 'id="4"'), 1).replace("Shops_in_the_town", "Houses_in_the_town")
        def fetch(url):
            return houses if "Houses_in_the_town" in url else html
        manifest, offer, house = sales.bg.collect(fetch, TIME, sale=True)
        self.assertEqual(manifest["pages"], [1, 1])
        self.assertEqual(house["property_type"], "House")
        with self.assertRaises(ValueError):
            sales.bg.collect(lambda _: html, TIME, sale=True)
        self.assertTrue(offer["price_from"])
        self.assertEqual((offer["area_sqm"], offer["area_max_sqm"]), ("65.00", "90.00"))
        with self.assertRaises(ValueError):
            sales.bg.collect(lambda _: html.replace("000 €", "000 € /month"), TIME, sale=True)

    def test_home_categories_and_pagination(self):
        def fetch(url, **kwargs):
            if not kwargs:
                i = 922 if url.endswith("/houses-in-sofia/") else list(sales.CATEGORIES).index(url.split("/")[-2].split("-apartments")[0]) + 1
                mappings = json.dumps([dict(url=url, terms=[878, 907, i], post_id=i)])
                return f"""<div class="js-properties-listing" data-sales-term-ids="907"
                  data-url-mappings='{mappings}'></div>
                  <i data-filter-type="city" data-filter-value="878"></i>
                  <i data-filter-type="property_type" data-filter-value="{i}"></i>"""
            key = parse_qs(urlsplit(url).query)["post_id"][0]
            html = home_page("flat", key) + home_page("flat", 10).replace("/property/", "/project/")
            return json.dumps(dict(success=True, data=dict(content_html=html)))
        records = sales.home_sales(fetch, TIME)
        self.assertEqual(records[0]["pages"], [1] * 5)
        self.assertEqual(records[-1]["property_type"], "Къща")
        self.assertEqual(records[1]["period"], "total")
        with self.assertRaises(ValueError):
            sales.home_sales(lambda url, **kw: fetch(url, **kw).replace('"success": true', '"success": false'), TIME)
