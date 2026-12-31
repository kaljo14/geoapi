import unittest

from scrape_home2u import collect, SEARCH


def page(kind, post):
    return f"""<h1>Find a {kind} for rent in Sofia</h1>
    <div class="js-properties-listing"><article class="card-property">
    <div class="card-property__gallery"><a href="https://home2u.bg/en/property/{kind}-2/"></a></div>
    <button class="js-follow" data-post-id="{post}"></button>
    <div class="card-property__body-meta">Centre | Sofia</div>
    <div class="card-property__body-price"><strong>€ 1,599</strong></div>
    <div class="card-property__body-details">Area 118 m 2 Floor Ground floor</div>
    </article></div>"""


class Home2UTest(unittest.TestCase):
    def scan(self, shop):
        return collect(lambda url: shop if url == SEARCH else page("office", 2), "2026-01-01T00:00:00Z")

    def test_inventory(self):
        manifest, shop, office = self.scan(page("shop", 1))
        self.assertEqual(manifest["pages"], [1, 1])
        self.assertEqual(shop["price_eur"], "1599.00")
        self.assertEqual(shop["area_sqm"], "118.00")
        self.assertEqual(shop["floor"], 0)
        self.assertIsNone(shop["lat"])
        self.assertEqual(office["property_type"], "Офис")

    def test_reject_incomplete_or_wrong_catalogue(self):
        good = page("shop", 1)
        for bad in [page("shop", 2), good.replace("for rent", "for sale"),
                    good.replace("€", "$"), good.replace("Centre | Sofia", "Centre | Varna"),
                    good.replace("home2u.bg", "home2uXbg"), good.replace("card-property","other"),
                    good + '<a class="js-pagination-link">2</a>']:
            with self.subTest(html=bad), self.assertRaises(ValueError):
                self.scan(bad)

    def test_complete_label_and_other_fields(self):
        for phrase, want in (("2-4", None), ("2 plus 3", None), ("1 Floor 2", None),
                             ("2 of 6 Rooms 3", 2), ("Ground floor Bathrooms 1", 0), ("Basement", -1)):
            with self.subTest(phrase=phrase):
                listing = page("shop", 1).replace("Ground floor", phrase)
                self.assertEqual(self.scan(listing)[1]["floor"], want)
