import unittest
from unittest.mock import Mock

import scrape_imot as imot

NOW = '2026-04-04T10:00:00Z'
URL = imot.SALE + '/moderno-predgradie'
RENT = imot.RENT + '/zona-b-19'


class FailureTest(unittest.TestCase):
    def test_exit_protocol(self):
        classified = [
            (ValueError("challenge page"), 40),
            (imot.recovery.Recoverable("fetch retries exhausted site HTTP 429"), 41),
            (imot.recovery.Recoverable("fetch retries exhausted site HTTP 503"), 42),
            (imot.CatalogueMoved("Imot total changed district"), 43),
            (ValueError("wrong Imot card count district"), 44),
            (ValueError("unknown Imot price private-id"), 45),
            (ValueError("wrong Imot canonical site"), 46),
            (ValueError("some untrusted text HTTP 429"), 47),
        ]
        for error, code in classified:
            with self.subTest(code=code):
                self.assertEqual(int(imot.failure_code(error)), code)


def sample(serial=101, floor=2, area='80'):
    code = f'1b{170000000000000 + serial}'
    return dict(code=code, url=f'//www.imot.bg/obiava-{code}-prodava-dvustaen-apartament-grad-sofiya-moderno-predgradie',
                title='Продава 2-СТАЕН', district='град София, Модерно предградие',
                area=area, price='189 000 € Цената е без ДДС', floor=floor,
                photo='', signature='distinctive')


def result():
    return f"""<link rel="canonical" href="{URL}">
    <div class="SearchInfoLine">1 - 1 от общо 1 обява - Продава</div>
    <div class="item VIP" id="ida1r179743250986764">
      <a class="title saveSlink" href="//www.imot.bg/obiava-1r179743250986764-prodava-partsel-grad-sofiya-moderno-predgradie">Продава ПАРЦЕЛ<location>град София, Модерно предградие</location></a>
      <div class="price "><div>49&nbsp;990 €</div></div>
      <div class="info">286 кв.м, Ток, Вода, тел.: 000000000</div>
      <img class="pic" src="//imotstatic1.focus.bg/imot/photosimotbg/1/764/1r179743250986764_a.jpg">
    </div>"""


def rental(i):
    code = f"2d{170000000000000 + i}"
    return dict(sample(i), code=code, title="Дава под наем ОФИС", area=str(45 + i),
                url=f"//www.imot.bg/obiava-{code}-dava-pod-naem-ofis-grad-sofiya-zona-b-19",
                district="град София, Зона Б-19", signature=None)


def short_page():
    # Page 2 advertises 31 cards, but only 30 are visible.
    cards = ''.join(f"""<div class="item" id="ida{r['code']}">
        <a class="title" href="{r['url']}">{r['title']}<location>{r['district']}</location></a>
        <div class="price">500 €</div><div class="info">{r['area']} кв.м</div></div>"""
                    for r in map(rental, range(40, 70)))
    return f"""<link rel="canonical" href="{RENT}/p-2">
        <div class="SearchInfoLine">41 - 71 от общо 71 обяви</div>{cards}"""


class ImotTests(unittest.TestCase):
    def test_short_rental_page_refreshes_entire_district(self):
        rows = [rental(i) for i in range(71)]
        def load(url):
            if url == RENT:
                return 71, [rental(99), *rows[1:40]]
            return imot.page_data(short_page(), url)

        fresh = Mock(side_effect=[(71, rows[:40]), (71, rows[40:])])
        header, *ads = imot.collect({'zona-b-19': 71}, load, NOW, False, refresh=fresh)
        self.assertEqual([call.args[0] for call in fresh.call_args_list], [RENT, RENT+'/p-2'])
        self.assertEqual(header['pages'], [40, 31])
        self.assertEqual([ad['offer_id'] for ad in ads], [int(row['code'][2:]) for row in rows])

    def test_persistent_mismatch_rebuilds_only_from_valid_ranges(self):
        rows = [rental(i) for i in range(71)]
        pages = {RENT: (71, rows[:40]), RENT+'?kv_max=80': (36, rows[:36]),
                 RENT+'?kv_min=80': (36, rows[35:])}
        def load(url):
            if url == RENT+'/p-2':
                return imot.page_data(short_page(), url)
            return pages[url]

        header, *ads = imot.collect({'zona-b-19': 71}, load, NOW, False)
        self.assertEqual(header['pages'], [36, 35])
        self.assertEqual(header['total'], 71)
        self.assertEqual([ad['offer_id'] for ad in ads], [int(row['code'][2:]) for row in rows])

        # Neither an exact count with a swapped ID nor a small gap is safe.
        for replacement in ([*rows[35:40], rental(99), *rows[41:]], rows[35:-1]):
            pages[RENT+'?kv_min=80'] = (len(replacement), replacement)
            with self.assertRaisesRegex(imot.CatalogueMoved, 'rental split'):
                imot.read_district(load, RENT)
        pages[RENT+'?kv_min=80'] = (36, rows[35:])
        pages[RENT+'?kv_max=80'] = (36, [dict(rental(99), area='45'), *rows[1:36]])
        with self.assertRaisesRegex(imot.CatalogueMoved, 'missing 1 visible'):
            imot.read_district(load, RENT)
        pages[RENT+'?kv_max=80'] = (36, rows[:36])
        pages[RENT+'?kv_min=80'] = (36, [dict(rows[35], floor=3), *rows[36:]])
        with self.assertRaisesRegex(ValueError, 'conflicting Imot ID'):
            imot.collect({'zona-b-19': 71}, load, NOW, False)
        pages[RENT+'?kv_min=80'] = (None, rows[35:])
        with self.assertRaisesRegex(imot.CatalogueMoved, 'exceeds district total'):
            imot.read_district(load, RENT)

    def test_extra_rental_card_cannot_replace_a_real_listing(self):
        rows = [rental(i) for i in range(69)]
        pages = {RENT: (69, rows[:40]), RENT+'?kv_max=80': (36, rows[:36]),
                 RENT+'?kv_min=80': (34, rows[35:])}
        body = short_page().replace('41 - 71 от общо 71', '41 - 69 от общо 69')
        def load(url):
            return imot.page_data(body, url) if url == RENT+'/p-2' else pages[url]

        with self.assertRaisesRegex(imot.CatalogueMoved, 'missing 1 visible'):
            imot.read_district(load, RENT)
        # A repeated boundary card, on the other hand, is accounted for.
        body = body.replace(rental(69)['code'], rental(68)['code'])
        header, *ads = imot.collect({'zona-b-19': 69}, load, NOW, False)
        self.assertEqual(header['pages'], [36, 33])
        self.assertEqual(len(ads), 69)

    def test_deferred_rental_starts_fresh_and_stops_after_one_revisit(self):
        def moving(url):
            if url == RENT:
                return 71, [rental(i) for i in range(40)]
            if url == RENT+'/p-2':
                return imot.page_data(short_page(), url)
            return 0, []

        fresh = Mock(side_effect=moving)
        with self.assertRaisesRegex(imot.CatalogueMoved, 'rental split'):
            imot.collect({'zona-b-19': 71}, moving, NOW, False, refresh=fresh)
        self.assertEqual(sum(call.args == (RENT,) for call in fresh.call_args_list), 3)

        # The next district completes while the first one is deferred.
        calls = []
        def load(url):
            calls.append(url)
            if url.endswith('/other'):
                return 1, [rental(90)]
            if imot.RENT+'/other' not in calls:
                return moving(url)
            start = 0 if url == RENT else 40
            return 71, [rental(i) for i in range(start, min(start + 40, 71))]
        header, *ads = imot.collect({'zona-b-19': 71, 'other': 1}, load, NOW, False)
        self.assertEqual(header['pages'], [1, 40, 31])
        self.assertEqual(len(ads), 72)
        self.assertEqual(calls[-3:], [imot.RENT+'/other', RENT, RENT+'/p-2'])

    def test_invalid_rental_html_and_sales_do_not_trigger_repair(self):
        for url, body in [(RENT+'/p-2', short_page().replace('zona-b-19', 'another')),
                          (RENT+'/p-2', short_page().replace('41 - 71', '42 - 71')),
                          (RENT+'/p-2', short_page().replace('class="price"', 'class="other"')),
                          (URL, result().replace('1 - 1 от общо 1', '1 - 2 от общо 2'))]:
            fresh = Mock()
            with self.assertRaises(ValueError) as caught:
                imot.read_district(lambda u: imot.page_data(body, u), url, fresh)
            self.assertNotIsInstance(caught.exception, imot.CatalogueMoved)
            fresh.assert_not_called()

    def test_plot(self):
        total, items = imot.page_data(result(), URL)
        self.assertEqual(total, 1)
        row = imot.adapt(items[0], NOW, True)
        self.assertEqual((row['offer_id'], row['property_type']), (179743250986764, 'Парцел/Терен'))
        self.assertEqual((row['price_eur'], row['area_sqm']), ('49990.00', '286.00'))
        self.assertIn('focus.bg', row['image_url'])
        self.assertNotIn('тел.', str(items))

    def test_no_implicit_conversion(self):
        row = imot.adapt(dict(sample(), price='140000 $'), NOW, True)
        self.assertEqual((row['currency'], row['price_usd'], row['price_eur']), ('USD', '140000.00', None))

    def test_rental(self):
        item = sample()
        item.update(title='Дава под наем ОФИС', code='2d170000000000101',
                    url='//www.imot.bg/obiava-2d170000000000101-dava-pod-naem-ofis-grad-sofiya-tsentar',
                    price='Цена при запитване', photo='//evil.test/image.jpg')
        row = imot.adapt(item, NOW, False)
        self.assertEqual((row['period'], row['price_eur']), ('month', None))
        self.assertNotIn('image_url', row)
        with self.assertRaises(ValueError):
            imot.adapt(item, NOW, True)

    def test_split_overlaps_and_reposts(self):
        data = {URL: (None, []), URL+'?kv_max=80': (2, [sample(102), sample(101)]),
                URL+'?kv_min=80': (3, [sample(102), sample(101), sample(103, floor=3, area='81')])}
        header, first, second = imot.collect({'moderno-predgradie': 3}, data.__getitem__, NOW, True)
        self.assertEqual(header['pages'], [1, 1])
        self.assertEqual(header['total'], 2)
        self.assertEqual(first['offer_id'], 170000000000101)
        self.assertEqual(first['reposts'], ['https:' + sample(102)['url']])
        self.assertEqual(second['floor'], 3)
        self.assertEqual(first['vat'], 'excluded')

    def test_similar_units_and_conflicts(self):
        for change in (dict(signature=None), dict(price='185 000 €'), dict(floor=4)):
            one, two = sample(), dict(sample(102), **change)
            header, *_ = imot.collect({'moderno-predgradie': 2}, lambda _: (2, [one, two]), NOW, True)
            self.assertEqual(header['total'], 2)
        with self.assertRaises(ValueError):
            imot.collect({'moderno-predgradie': 2}, lambda _: (2, [sample(), sample(floor=4)]), NOW, True)

    def test_bad_scope_and_incomplete_pages(self):
        for change in (dict(url='//evil.test'), dict(district='София област, Център'), dict(price='100 BGN')):
            with self.assertRaises(ValueError):
                imot.adapt(dict(sample(), **change), NOW, True)
        for body in (result().replace('1 - 1', '1 - 2'), result().replace('ida1', 'other'), 'captcha'):
            with self.assertRaises(ValueError):
                imot.page_data(body, URL)
        with self.assertRaises(ValueError):
            list(imot.district_pages(lambda _: (None, []), URL))
        with self.assertRaises(ValueError):
            list(imot.district_pages(lambda _: (41, [sample()]), URL))

    def test_stale_rental_index(self):
        items = [dict(sample(i), code=f"2d{170000000000000+i}", title="Дава под наем ОФИС",
                      url=f"//www.imot.bg/obiava-2d{170000000000000+i}-dava-pod-naem-ofis-grad-sofiya-tsentar",
                      signature=None) for i in range(144)]
        def load(url):
            start = (int(url[-1])-1)*40 if "/p-" in url else 0
            return 144, items[start:start+40]
        def run(count):
            return imot.collect({"mladost-3": 138}, load, NOW, False, refresh=load,
                                refresh_index=lambda: {"mladost-3": count})
        self.assertEqual(run(144)[0]["pages"], [40, 40, 40, 24])
        with self.assertRaisesRegex(ValueError, "district coverage"):
            run(138)

    def test_more_than_40(self):
        items = [sample(i) for i in range(41)]
        pages = {URL: (41, items[:40]), URL+'/p-2': (41, items[40:])}
        self.assertEqual(list(imot.district_pages(pages.__getitem__, URL)), [items[:40], items[40:]])
        stable = pages.copy()
        pages[URL+'/p-2'] = (42, items[40:])
        self.assertEqual(imot.read_district(pages.__getitem__, URL, stable.__getitem__),
                         [items[:40], items[40:]])
        with self.assertRaises(ValueError):
            list(imot.district_pages(pages.__getitem__, URL))


class CityCommercialTest(unittest.TestCase):
    def test_exact_card_slots(self):
        for details, expected in (("100 кв.м, Партер от 6, ТЕЦ", 0),
                                  ("100,50 кв.м, ул. Тестова, Партер от 2", 0),
                                  ("100 кв.м, бул. Тест, 2-ри ет. от 4, тел.", 2),
                                  ("100 кв.м, 2-ри ет.", 2), ("100 кв.м, Сутерен от 5", -1),
                                  ("100 кв.м, партерен вход", None),
                                  ("100 кв.м, 2-ри ет. от 1", None),
                                  ("100 кв.м, друг офис, 2-ри ет. от 3", None),
                                  ("100 кв.м, Партер от 3, 1-ви ет. от 3", None),
                                  ("100 кв.м, Партер от 6 до 8", None),
                                  ("100 кв.м, Партер от 6 и сутерен", None),
                                  ("100 кв.м, Партер", None), ("офис, Партер от 5", None)):
            with self.subTest(details=details):
                self.assertEqual(imot.commercial_floor(details), expected)

    def test_ground_does_not_merge_ads(self):
        rows = [dict(rental(i), area="80", floor=0, signature="same") for i in [3, 4]]
        header, *ads = imot.collect({"zona-b-19": 2}, lambda _: (2, rows), NOW, False)
        self.assertEqual(header["total"], 2)
        self.assertTrue(all(x["floor"] == 0 and not x.get("reposts") for x in ads))

    def test_long_street_does_not_enable_a_new_repost_merge(self):
        from lxml import html
        ad = rental(3)

        def listing(street):
            extra = " ".join(f"дума{n}" for n in range(20))
            return imot.card(html.fromstring(f"""
            <div class="item" id="ida{ad['code']}">
              <a class="title" href="{ad['url']}">{ad['title']}<location>{ad['district']}</location></a>
              <div class="price">990 €</div>
              <div class="info">100 кв.м, ул. {street}, 2-ри ет. от 4, {extra}</div>
            </div>"""))

        self.assertIsNotNone(listing("Тест")["signature"])
        long_label = listing("А" * 65)
        self.assertEqual(long_label["floor"], 2)
        self.assertIsNone(long_label["signature"])

    def test_exact_vat_price_suffix(self):
        for suffix, expected in (("Цената е с включено ДДС", "included"),
                                 ("Не се начислява ДДС", "unknown"), ("Цената е без ДДС", "excluded")):
            row = imot.adapt(dict(rental(5), price="1 100 € " + suffix), NOW, False)
            self.assertEqual((row["vat"], row["price_eur"]), (expected, "1100.00"))
        for label in ("Цена без ДДС и такси", "Цената е с ДДС Цената е без ДДС"):
            with self.assertRaises(ValueError):
                imot.adapt(dict(rental(5), price="1 100 € " + label), NOW, False)
