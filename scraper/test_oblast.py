import unittest

import scrape_oblast as ob
from test_address import TIME, item, page
from test_bgproperties import card, toolbar
from test_home2u import page as home
from test_imot import result, URL
from test_imoti import site


class RegionalSaleTests(unittest.TestCase):
    def test_address_mixed_inventory(self):
        plot = dict(item(101), region_id=22, location_id=21, operation_id=1,
                    estateTypeLabel="Парцел/Терен", longitude=23.8,
                    location={"translated": {"name": "Самоков"}})
        city = dict(plot, id=102, region_id=23, location_id=4451)
        manifest, row = ob.address_sales(lambda _: page(1, [plot, city], 1, 2), TIME)
        self.assertEqual((manifest["pages"], row["neighborhood"], row["lng"]), ([1], "Самоков", 23.8))
        for bad in [dict(city, region_id=24), dict(plot, operation_id=2), plot]:
            with self.assertRaises(ValueError):
                ob.address_sales(lambda _: page(1, [plot, bad], 1, 2), TIME)
        with self.assertRaises(ValueError):
            ob.address_sales(lambda _: page(1, [plot], 1, 2), TIME)

    def test_imot_regional_decares(self):
        url = ob.imot.OBLAST + "/s-gaber"
        html = (result().replace(URL, url).replace("grad-sofiya-moderno-predgradie", "oblast-sofiya-s-gaber")
                .replace("град София, Модерно предградие", "с. Габер, област София")
                .replace("ПАРЦЕЛ", "ЗЕМЕДЕЛСКА ЗЕМЯ").replace("286 кв.м", "Нива, кат. 4, 2.013 дка"))
        _, cards = ob.imot.page_data(html, url)
        row = ob.imot.adapt(cards[0], TIME, True, oblast=True)
        self.assertEqual((row["area_sqm"], row["neighborhood"]), ("2013.00", "с. Габер"))
        with self.assertRaises(ValueError):
            ob.imot.adapt(cards[0], TIME, True)

    def test_imoti_unit_price_and_affordable_land(self):
        html = (site(prices=("50", "2 500"))[ob.imoti.SALE].replace("софия", "софия-област")
                .replace("София, Редута", "София област, гр.Самоков")
                .replace("Двустаен апартамент", "Парцел"))
        _, suspect, land = ob.imoti_sales(lambda _: html, TIME)
        self.assertIsNone(suspect["price_eur"])
        self.assertEqual(land["price_eur"], "2500.00")
        with self.assertRaises(ValueError):
            ob.imoti_sales(lambda _: html.replace("<span>2", "<span>13"), TIME)

    def test_bg_near_sofia_excludes_other_provinces(self):
        def house(key, town):
            return (card(key, "€ 99 000").replace("Shop", "House").replace("For rent", "For sale")
                    .replace("for_rent_in", "for_sale_near").replace("Sofia , Quarter Test", "Near Sofia , " + town))
        html = (f'<link rel="canonical" href="{ob.BG}"><div class="button-wrapper">2 from 2 results</div>'
                + house(1, "Herakovo") + house(2, "Pernik"))
        _, row = ob.bg_sales(lambda _: html, TIME)
        self.assertEqual(row["neighborhood"], "Herakovo")

    def test_bg_missing_footer_still_requires_complete_pages(self):
        next_page = ob.BG.removesuffix(".html") + "1.html"
        first = (f'<link rel="canonical" href="{ob.BG}"><link rel="next" href="{next_page}">'
                 + toolbar(31) + "".join(card(i) for i in range(1, 31)))
        house = (card(31, "€ 99 000").replace("Shop", "House").replace("For rent", "For sale")
                 .replace("for_rent_in", "for_sale_near").replace("Sofia , Quarter Test", "Near Sofia , Herakovo"))
        last = f'<link rel="canonical" href="{next_page}"><link rel="prev" href="{ob.BG}">' + toolbar(31) + house
        pages = {ob.BG: first, next_page: last}
        manifest, row = ob.bg_sales(pages.__getitem__, TIME)
        self.assertEqual((manifest["pages"], row["offer_id"]), ([0, 1], 31))
        for url, bad in [(ob.BG, first.replace(card(5), "")),
                         (ob.BG, first.replace(next_page, ob.BG)),
                         (next_page, last.replace('rel="prev"', 'rel="other"')),
                         (next_page, last.replace(toolbar(31), toolbar(32) + card(32))),
                         (next_page, last.replace(house, card(1))),
                         (next_page, last.replace(house, ""))]:
            with self.subTest(url=url), self.assertRaises(ValueError):
                ob.bg_sales({**pages, url: bad}.__getitem__, TIME)

    def test_home_scope(self):
        for location in ("Sofiya, province | city Svoge", "city Svoge | Sofiya, province", "Centre | Sofia"):
            cards = ob.common.document(home("house", 3).replace("Centre | Sofia", location)).select(".card-property")
            rows = ob.sales.home.parse_cards(cards, "Къща", TIME, sale=True, region="Sofiya, province")
            if location == "Centre | Sofia":
                with self.assertRaises(ValueError):
                    list(rows)
            else:
                self.assertEqual(next(rows)["neighborhood"], "city Svoge")
