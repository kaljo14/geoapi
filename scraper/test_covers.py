import unittest

import gallery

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
        second = url.replace("1.jpg", "2.jpg")
        row = dict(item(101), imageUrl370=url, restOfTheImagesURLs370=[url, second, None])
        catalog = pages()
        catalog[address.SEARCH + '&page=1'] = page(1, [row, dict(item(102), imageUrl370={})])
        records = simulate(catalog, [])
        self.assertEqual(records[1]['image_url'], url)
        self.assertEqual(records[1]['image_urls'], [url, second])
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
        row = next(iter(home.parse(html, 'shop', 'Магазин', TIME)))
        self.assertEqual(row['image_url'], url)
        self.assertEqual(row['image_urls'], [url, url.replace('shop', 'second')])

    def test_detail_galleries_exclude_unrelated_images(self):
        for source, path, prefix, template in [
            ('address', '/sofia-offer101', 'https://address.bg/storage/uploads/offers/101/101/1000x666/',
             '<a class="image" href="{}"></a>'),
            ('imot', '/obiava-1c179691299246993-prodava',
             'https://imotstatic3.focus.bg/imot/photosimotbg/1/993//big1/1c179691299246993_',
             '<img class="carouselimg" data-src="{}">'),
            ('bgproperties', '/test', 'https://static.bulgarianproperties.com/property-images/big/',
             '<div class="property-gallery"><span data-icon-type="image" href="{}#gallery-wrapper"></span></div>'),
            ('home2u', '/en/property/shop/', 'https://home2u.skyholding.media/2026/08/',
             '<div class="js__main-slides"><div class="slide__image"><img data-lazy-src="{}"></div></div>'),
            ('imoti', '/shop.htm', 'https://imoti.bg/assets/offers/large/', '<a data-fancybox="gallery" href="{}"></a>'),
        ]:
            with self.subTest(source=source):
                urls = [prefix + '1.jpg', prefix + '2.jpg']
                html = '<img src="' + prefix + 'agent.jpg">' + ''.join(
                    template.format(url) for url in [*urls, urls[0], 'https://example.org/other.jpg'])
                self.assertEqual(gallery.photos(source, gallery.PORTALS[source][0] + path, html), urls)

    def test_batch_continues_after_missing_and_pauses_on_throttle(self):
        import contextlib
        import io
        import json
        from unittest.mock import Mock
        reader = Mock()
        url = 'https://imoti.bg/assets/offers/large/'
        images = [url + '1.jpg', url + '2.jpg']
        reader.fetch.side_effect = [
            ValueError("HTTP 404"),
            ''.join(f'<a data-fancybox="gallery" href="{src}"></a>' for src in images),
            ValueError("HTTP 429"),
        ]
        output = io.StringIO()
        with contextlib.redirect_stdout(output):
            gallery.process_batch('imoti', reader, [json.dumps('https://imoti.bg/shop.htm')] * 4)
        self.assertEqual([json.loads(line) for line in output.getvalue().splitlines()], [[], images, None])
        self.assertEqual(reader.fetch.call_count, 3)
