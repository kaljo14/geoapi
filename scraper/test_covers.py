import unittest

import scrape_address as address
import scrape_bgproperties as bg
import scrape_home2u as home
import scrape_sales as sales
from test_address import TIME, item, page, pages, simulate
from test_bgproperties import site
from test_home2u import page as home_page


class CoverTests(unittest.TestCase):
    def test_address_rental_and_sale(self):
        url = 'https://address.bg/storage/uploads/offers/101/101/370x200/1.jpg'
        row = dict(item(101), imageUrl370=url)
        catalog = pages()
        catalog[address.SEARCH + '&page=1'] = page(1, [row, dict(item(102), imageUrl370={})])
        records = simulate(catalog, [])
        self.assertEqual(records[1]['image_url'], url)
        self.assertNotIn('image_url', records[2])
        row.update(operation_id=1, estateTypeLabel='Двустаен апартамент')
        self.assertEqual(sales.address_sales(lambda _: page(1, [row], 1, 1), TIME)[1]['image_url'], url)

    def test_property_image_not_agent(self):
        url = 'https://static.bulgarianproperties.com/property-images/medium1/101.jpg'
        catalog = site()
        catalog[bg.SEARCH] = catalog[bg.SEARCH].replace('<a class="title"',
            f'<img src="https://example.org/agent.jpg"><a class="image"><img data-src="{url}"></a><a class="title"', 1)
        records = bg.collect(catalog.__getitem__, TIME)
        self.assertEqual(records[1]['image_url'], url)
        self.assertNotIn('image_url', records[2])

    def test_home_first_gallery_photo(self):
        url = 'https://home2u.skyholding.media/2026/08/shop.jpg'
        html = home_page('shop', 1).replace('</a>', f'</a><img src="data:image/svg+xml," data-lazy-src="{url}">'
                                             '<img src="https://home2u.skyholding.media/2026/08/second.jpg">')
        self.assertEqual(next(iter(home.parse(html, 'shop', 'Магазин', TIME)))['image_url'], url)
