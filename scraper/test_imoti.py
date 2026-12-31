import unittest

import scrape_imoti as imoti

TIME = "2026-04-01T10:00:00Z"


def site(ids=(101, 102), floors=(2, 2), prices=("165 000", "165")):
    pages, cards = {}, []
    for key, floor, price in zip(ids, floors, prices):
        url = f"https://imoti.bg/продажби/двустаен-апартамент/софия/редута-{key}.htm"
        cards.append(f"""<article class="product-classic">
        <a data-mh="offer_title" href="{url}/di:софия">Двустаен апартамент</a>
        <div class="btext">София, Редута</div><li><span title="площ"></span>43,5 кв.м.</li>
        <div class="product-classic-price">{price} EUR</div></article>""")
        pages[url] = f"""<h2 class="breadcrumbs-custom-title2">ID: {key} Имот</h2>
        <tr class="list-terms-inline"><td>Населено място</td><td>София</td></tr>
        <tr class="list-terms-inline"><td>Етаж</td><td>{floor} от 5</td></tr>
        <div class="tdescription">{' '.join('word'+str(i) for i in range(90))}</div>"""
    pages[imoti.SALE] = f"""<div class="tag-inline"><span>2</span></div>
        <select id="pagination" data-url="{imoti.SALE}"><option selected value="1">1</option></select>
        <div class="products-container">{''.join(cards)}</div>"""
    return pages


class ImotiTests(unittest.TestCase):
    def test_houses(self):
        pages = site()
        pages[imoti.SALE] = pages[imoti.SALE].replace("Двустаен апартамент", "Къща", 1)
        header, house, flat = imoti.collect(pages.__getitem__, TIME, True)
        self.assertEqual([house["property_type"], flat["property_type"]], ["Къща", "Двустаен апартамент"])

    def test_repost(self):
        pages = site()
        pages[next(iter(pages))] = pages[next(iter(pages))].replace('word10', 'edited')
        header, row = imoti.collect(pages.__getitem__, TIME, True)
        self.assertEqual(header['pages'], [1])
        self.assertEqual((row['offer_id'], row['area_sqm'], row['price_eur']), (101, '43.50', '165000.00'))

    def test_keep_separate(self):
        for pages in (site(floors=(2, 3)), site(prices=("160 000", "165 000")),
                      {k: v.replace("tdescription", "missing") for k, v in site().items()}):
            header, a, b = imoti.collect(pages.__getitem__, TIME, True)
            self.assertEqual(header["total"], 2)
            self.assertNotEqual(a["offer_id"], b["offer_id"])

    def test_repeat_and_conflict(self):
        pages = site(ids=(101, 101), prices=("165 000", "165 000"))
        self.assertEqual(len(imoti.collect(pages.__getitem__, TIME, True)), 2)
        with self.assertRaises(ValueError):
            imoti.collect(site(ids=(101, 101)).__getitem__, TIME, True)

    def test_monthly_rent(self):
        def rental(value):
            return value.replace('продажби', 'наеми').replace('Двустаен апартамент', 'Офис').replace(
                'двустаен-апартамент', 'офис').replace('EUR', r'EUR\месец')
        pages = {rental(k): rental(v) for k, v in site(floors=(0, 3), prices=("950", "15")).items()}
        header, a, b = imoti.collect(pages.__getitem__, TIME)
        self.assertEqual(header['version'], 'imoti-v1')
        self.assertEqual((a['price_eur'], a['period'], a['floor']), ('950.00', 'month', 0))
        self.assertIsNone(b['price_eur'])

    def test_bad_scope_units_and_coverage(self):
        for before, after in [('>2</span>', '>3</span>'), ('EUR', 'BGN'), ('/софия/', '/варна/'),
                              ('selected', ''), ('София,', 'София област,')]:
            pages = site()
            pages[imoti.SALE] = pages[imoti.SALE].replace(before, after)
            with self.assertRaises(ValueError):
                imoti.collect(pages.__getitem__, TIME, True)

    def test_ambiguous_and_named(self):
        pages = site()
        body = pages[next(iter(pages))]
        for value, expected in (("Сутерен от 5", -1), ("1-ви от 4", 1), ("3 от 2", None),
                                ("2 от 3 или 4", None), ("1 от 2 и 3", None)):
            row = {"offer_id": 101, "floor": None}
            imoti.enrich(row, body.replace("2 от 5", value))
            self.assertEqual(row["floor"], expected)
        row = {"offer_id": 101, "floor": None}
        imoti.enrich(row, body + '<tr class="list-terms-inline"><td>Етаж</td><td>3</td></tr>')
        self.assertIsNone(row["floor"])
