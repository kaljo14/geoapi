"""Street-level consistency. Never use these comparisons to pick a point."""
import unittest

from streets import Directory, abbreviated


class StreetTests(unittest.TestCase):
    def setUp(self):
        self.index = Directory()
        self.full = "bul", "aleksandar stamboliyski"
        self.short = "bul", "al stamboliyski"
        self.index.mapped(False, "бул. Александър Стамболийски", ["център"])

    def test_strict_prefix_rules_and_distinct_numbers(self):
        self.assertTrue(abbreviated(self.short, self.full))
        for token in (("bul", "a stamboliyski"), ("ul", "al stamboliyski"), ("bul", "al st"),
                      ("bul", "al v stamboliyski"), ("bul", "stamboliyski"), ("bul", "ar stamboliyski")):
            self.assertFalse(abbreviated(token, self.full))
        for region in ("център", "банишора"):
            self.index.registered("бул. Александър Стамболийски", "2", region)
        self.assertIsNone(self.index.spelling(self.short))
        self.assertEqual(self.index.spelling(self.short, expand=True), self.full)
        self.assertIsNone(self.index.spelling(self.short, expand=True, require_registry=True))
        self.index.registered("бул. Александър Стамболийски", "4", "център")
        self.assertEqual(self.index.spelling(self.short, expand=True, require_registry=True), self.full)

    def test_more_than_one_possible_expansion_and_untyped_collision(self):
        self.index.mapped(False, "Алекси Стамболийски", ["друг квартал"])
        self.assertIsNone(self.index.spelling(self.short, expand=True))
        self.index.mapped(False, "бул. Алекси Стамболийски", ["център"])
        self.assertIsNone(self.index.spelling(self.short, expand=True))
        self.assertEqual(self.index.spelling(self.full), self.full)

    def test_square_and_district_are_not_interchangeable(self):
        self.index.mapped(True, "пл. Орех", ["център"])
        self.assertEqual(self.index.spelling(("pl", "oreh")), ("pl", "oreh"))
        self.assertIsNone(self.index.spelling(("ul", "oreh")))
        roads = type("Fake", (), {"check": lambda *_: "not_attested", "boundaries": {"център": 1, "изток": 1}})()
        row = dict(district="Център", clue={"kind": "pl", "name": "oreh"})
        self.assertEqual(self.index.evidence(row, roads)[1], "square")
        row["district"] = "Изток"
        self.assertEqual(self.index.evidence(row, roads)[1], "map_disagreement")
        self.index.near[(("pl", "oreh"), "изток")] = 25
        self.assertEqual(self.index.evidence(row, roads)[1:], ("map_disagreement", 25))
        roads.boundaries["изток"] = 2
        self.assertEqual(self.index.evidence(row, roads)[1], "unresolved_area")
