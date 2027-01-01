"""Entirely synthetic reference groups. Never score a probe on its own type."""
import unittest

from roadcheck import Evidence


class RoadTypes(unittest.TestCase):
    def setUp(self):
        self.data = Evidence()
        self.data.ingest(("osm_boundary", "тест", 1))
        self.data.ingest(("osm_road", "Гора", ["тест"]))
        self.data.ingest(("cad_road", "ул. Гора", "1", "тест"))
        self.ident = ("тест", "gora")
        self.ad = dict(district="Тест", clue={"kind": "bul", "name": "gora"})

    def test_require_two_distinct_numbers_and_no_other_type(self):
        self.data.ingest(("cad_road", "ул. Гора", "1", "тест"))
        self.assertIsNone(self.data.flag(self.ad))
        self.data.ingest(("cad_road", "ул. Гора", "2", "тест"))
        self.assertEqual(self.data.flag(self.ad), "street_type_sources_split")
        self.data.ingest(("masked", "places", "улица Гора", "тест", 5))
        self.assertEqual(self.data.flag(self.ad), "street_type_recheck")
        self.data.ingest(("cad_road", "бул. Гора", "3", "тест"))
        self.assertIsNone(self.data.predictions(self.ident)["veto_single_opposition"])
        self.assertNotEqual(self.data.flag(self.ad), "street_type_recheck")

    def test_hold_target_out_before_using_any_reference_votes(self):
        self.data.ingest(("cad_road", "ул. Гора", "2", "тест"))
        self.data.ingest(("masked", "places", "ул. Гора", "тест", 100))
        read = self.data.references()["places"]
        self.assertEqual(read["groups"], 1)
        self.assertEqual(read["all"]["require_other_source"]["predictions"], 0)
        self.data.ingest(("masked", "census", "ул. Гора", "тест", 1))
        self.assertEqual(self.data.references()["places"]["all"]["require_other_source"]["exact"], 1)
        self.data.ingest(("masked", "places", "бул. Гора", "тест", 1))
        read = self.data.references()
        self.assertEqual(read["places"]["ambiguous"], 1)
        self.assertEqual(read["places"]["all"]["require_other_source"]["unsupported"], 1)
        self.assertEqual(read["census"]["all"]["require_other_source"]["predictions"], 0)

    def test_alias_cannot_cure_competing_map_or_district(self):
        for n in ("1", "2"):
            self.data.ingest(("cad_road", "ул. Стара Гора", n, "тест"))
        other = "тест", "stara gora"
        self.data.ingest(("variant", "old", "Гора", "Стара Гора", "тест"))
        self.assertIsNone(self.data.predictions(other)["also_official_spelling"])
        self.data.ingest(("variant", "official", "Гора", "Стара Гора", "тест"))
        self.assertEqual(self.data.predictions(other)["also_official_spelling"], "ul")
        self.data.ingest(("osm_road", "бул. Стара Гора", ["тест"]))
        self.assertIsNone(self.data.predictions(other)["also_official_spelling"])
        self.data.ingest(("osm_boundary", "тест", 2))
        self.assertIsNone(self.data.flag(self.ad))

    def test_district_and_original_spelling_collisions(self):
        self.data.ingest(("cad_road", "ул. Гора", "2", "съседен"))
        self.assertIsNone(self.data.predictions(self.ident)["include_untyped"])
        self.data.ingest(("cad_road", "ул. Горъ", "3", "тест"))
        self.assertIsNone(self.data.predictions(self.ident)["veto_single_opposition"])
        self.assertNotIn("lng", self.data.listings([self.ad]))
        self.assertEqual(self.ad, dict(district="Тест", clue={"kind": "bul", "name": "gora"}))
