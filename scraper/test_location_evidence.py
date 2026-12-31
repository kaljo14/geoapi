import json
import unittest
from gallery import photos
from location_evidence import evidence

URL = "https://www.imot.bg/obiava-1c178462619425660-prodava-tristaen-apartament-grad-sofiya-lozenets"
SHOP = "https://www.imot.bg/obiava-2c178462619425660-dava-pod-naem-magazin-grad-sofiya-tsentar-bul-vitosha"


def page(text="", data=None, url=URL):
    code = url.split("obiava-")[1].split("-")[0]
    heading = "Дава под Наем МАГАЗИН" if url == SHOP else "Продава 3-СТАЕН"
    district = "Център" if url == SHOP else "Лозенец"
    return (f'<link rel="canonical" href="{url}"><div class="obTitle"><h1>{heading}'
            f'<span>Обява: {code}</span></h1></div><div class="advHeader">'
            f'<div class="location">град София, {district}</div></div>'
            '<div class="moreInfo"><div class="text">' + text + '</div></div>'
            '<div class="location">град София, ул. Служебна №100</div>'
            '<script type="application/ld+json">' + json.dumps(data or {}) + '</script>')


class TestLocationEvidence(unittest.TestCase):
    def test_generic_and_contact_fields_are_never_property_evidence(self):
        doc = page("Контакт с агенция на ул. Тестова №23", {
            "@type": "Organization", "address": {"streetAddress": "ул. Карнеги №11а"},
            "geo": {"latitude": 42.67, "longitude": 23.33}})
        info = evidence(doc, URL)
        self.assertTrue(info["generic"])
        self.assertNotIn("address", info)
        self.assertNotIn("point", info)
        self.assertNotIn("Тестова", str(info))

    def test_number_letter_and_multiple_addresses(self):
        self.assertEqual(evidence(page("ул. Примерна №17а"), URL)["address"], "ул. Примерна №17а")
        self.assertEqual(evidence(page("ул. Първа №12; ул. Втора №19"), URL)["category"], "conflict")
        self.assertNotIn("address", evidence(page("до ул. Тестова №23"), URL))
        self.assertNotIn("address", evidence(page("ул. Цар Иван Асен II"), URL))
        self.assertNotIn("address", evidence(page(), URL + "-ul-primerna"))

    def test_building_not_unit(self):
        self.assertEqual(evidence(page("идентификатор: 68134.12.34.56"), URL)["building"], "68134.12.34.56")
        self.assertNotIn("building", evidence(page("идентификатор: 68134.12.34.56.7"), URL))

    def test_explicit_shop_address_is_a_review_candidate_only(self):
        for marker in ("", "номер ", "No. ", "Nº ", "N° "):
            doc = page(f'Адрес на магазина: бул. „Витоша“ {marker}21а.', url=SHOP)
            result = photos("imot", SHOP, doc, locations=True)["location"]
            self.assertEqual(result["rule"], "imot-property-v3")
            self.assertEqual(result["category"], "address")
            self.assertEqual(result["address"], 'бул. „Витоша“ №21а')
            self.assertNotIn("point", result)
            self.assertNotIn("building", result)
            self.assertNotIn("Служебна", str(result))
        info = evidence(page('Адрес на обекта: ул. "Искър" 9; ул. Друга №17а', url=SHOP), SHOP)
        self.assertEqual(info["category"], "conflict")
        self.assertNotIn("address", info)

    def test_street_hint_contact_measurement_or_range_is_not_a_house_number(self):
        for line in ('ул. „Искър“ 17', 'Адрес на офиса: ул. „Искър“ 17',
                     'Адрес на магазина: ул. „Искър“ 17 кв.м',
                     'Адрес на обекта: ул. „Искър“ 17/19', 'Адрес на имота: ул. 8',
                     'Адрес на имота: ул. „186“ 5', 'Адрес на обекта: Младост 4',
                     'Контакт: адрес на магазина: ул. „Искър“ 17',
                     'до пл. Гарибалди №12', 'ул. „Искър“ №17–19', 'ул. Примерна №12/14'):
            with self.subTest(line=line):
                result = evidence(page(line, url=SHOP), SHOP)
                self.assertEqual(result["category"], "street")
                self.assertNotIn("address", result)
                self.assertNotIn("point", result)

    def test_scoped_coordinates_and_gallery_protocol(self):
        item = {"@type": "Apartment", "url": URL, "geo": {"latitude": 42.68, "longitude": 23.32}}
        doc = page(data={"@type": "Offer", "itemOffered": item})
        result = photos("imot", URL, doc, locations=True)
        self.assertEqual(result["location"]["point"], (23.32, 42.68))
        self.assertEqual(result["photos"], photos("imot", URL, doc))
        self.assertNotIn("point", evidence(doc, URL + "-other"))
        item["geo"]["latitude"] = 48
        self.assertNotIn("point", evidence(page(data=item), URL))

    def test_challenge_is_not_evidence(self):
        with self.assertRaises(ValueError):
            photos("imot", URL, "<title>Just a moment</title>", locations=True)
