import unittest

import scrape_imot as imot

NOW = '2026-04-04T10:00:00Z'
URL = imot.SALE + '/moderno-predgradie'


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


class ImotTests(unittest.TestCase):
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
