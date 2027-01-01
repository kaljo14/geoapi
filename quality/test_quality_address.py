"""Small references with invented local IDs and explicit abstentions."""
import json
from pathlib import Path
import tempfile
import unittest

from address import OtherUses, Registry, Result, evaluate, fold, from_fields, parse, road_slug
from geography import Roads

ONE = "68134.1.1.1"
TWO = "68134.1.1.2"
LABEL = "ул. Гора №12а"
STORED = 'гр. София, район Тест, ул. "Гора" №12А'
OLD = "ул гора 12а"


class TestRegistry(unittest.TestCase):
    def setUp(self):
        self.ref = Registry()
        self.ref.add_building(ONE, STORED, OLD, False)

    def test_a_second_registry_road_is_a_veto_not_a_unique_suffix(self):
        junction = 'гр. София, район Тест, бул. Първи, ул. "Гора" №12А'
        self.ref.add_building(TWO, junction, OLD, False)
        self.ref.add_support(ONE, "ул. Гора", "12а")
        self.assertEqual(self.ref.review(LABEL), Result("ambiguous"))
        solo = Registry()
        solo.add_building(TWO, junction, OLD, False)
        solo.add_support(TWO, "ул. Гора", "12а")
        self.assertEqual(solo.review(LABEL), Result("ambiguous"))

    def test_normalization_type_titles_and_number(self):
        self.assertEqual(parse('улица „Гора“ № 12 А'), (("ул", "гора", "12а"), False))
        self.assertEqual(parse(STORED), parse(LABEL))
        self.assertNotEqual(parse("бул. Гора №12а"), parse(LABEL))
        self.assertNotEqual(parse("ул. Гора №12"), parse(LABEL))
        self.assertNotEqual(parse("ул. Гора №12a"), parse(LABEL))  # Latin vs Cyrillic.
        self.assertEqual(from_fields("улица Д-р Име", "14А", "а", titles=True), ("ул", "доктор име", "14а"))
        self.assertIsNone(from_fields("ул. Гора", "12Б", "А"))
        self.assertEqual(road_slug("бул. Цар Борис III"), "bul tsar boris iii")

    def test_no_prefix_matches(self):
        for bad in ("бл. 4", "Гора №12", "ул. Гора", "ул. Гора №12-14", "ул. Гора №12/14",
                    "до ул. Гора №12А", "ул. Гора №12А ап.3", "ул. Гора №12А и №12Б",
                    "гр. Варна, ул. Гора №12а", "ул. Гора №12А, офис 1"):
            with self.subTest(bad=bad):
                self.assertEqual(self.ref.review(bad).status, "invalid")
        self.assertEqual(self.ref.review(LABEL + ", вх. А"), Result("qualified"))

    def test_corroboration_required(self):
        self.assertEqual(self.ref.review(LABEL), Result("uncorroborated"))
        self.ref.add_support(ONE, "ул. Гора", "12-А")
        self.assertEqual(self.ref.review(LABEL), Result("review", ONE))
        self.assertEqual(self.ref.review(LABEL, building_id=TWO), Result("conflict"))
        self.ref.add_building(TWO, "гр. София, ул. Тест №1", "ул тест 1", False)
        self.ref.add_support(TWO, "ул. Гора", "12а")
        self.assertEqual(self.ref.review(LABEL), Result("ambiguous"))

    def test_fold_and_cyrillic_suffix_do_not_depend_on_formatting(self):
        self.assertEqual(parse("ул. Гора №12-А"), parse(LABEL))
        for title in ('ул. Ген. Майоров', 'улица „Ген. Майоров“', 'ул. Генерал Майоров'):
            self.assertEqual(fold(title), fold('улица Генерал Майоров'))

    def test_a_garage_can_veto_but_never_confirm(self):
        self.ref.add_building(TWO, "гр. София, ул. Бор №7", "ул бор 7", False)
        self.ref.add_support(ONE, "ул. Гора", "12а", role="garage")
        self.assertIsNone(self.ref.review(LABEL).building)
        self.ref.add_support(ONE, "ул. Гора", "12а")
        self.assertEqual(self.ref.review(LABEL).building, ONE)
        self.ref.add_support(TWO, "ул. Гора", "12а", role="garage")
        self.assertIsNone(self.ref.review(LABEL).building)
        with self.assertRaises(ValueError):
            self.ref.add_support(ONE, "ул. Гора", "12а", role="retail")

    def test_untyped_outline_needs_explicit_unique_local_type(self):
        with tempfile.TemporaryDirectory() as tmp:
            for near, accepted in (([], False), (["Гора"], False), (["бул. Гора"], False),
                                   (["улица Гора", "бул. Гора"], False), (["улица Гора"], True)):
                ref = Registry()
                ref.add_building(ONE, STORED, OLD, False)
                ref.add_support(ONE, "ул. Гора", "12а", role="studio")
                path = Path(tmp) / "map"
                row = ["osm_probe", "building", "Гора", "12а", None, OLD, [ONE], near]
                path.write_text(json.dumps(row))
                ref.add_osm(path, None)
                self.assertEqual(ref.review(LABEL).building, ONE if accepted else None)
                self.assertIsNone(ref.typed_outlines.lookup(parse(LABEL)[0]).building)

    def test_cross_sector_screen_cannot_see_its_own_labels_or_rescue_a_conflict(self):
        def row(group, building):
            return (group, "ул. Гора", "12а", None, OLD, [building])
        target = row("retail", ONE)
        current = Result("review", ONE)
        for references, want in (([target], None), ([target, row("retail", TWO)], None),
                                 ([target, row("census", ONE)], None), ([target, row("office", ONE)], ONE),
                                 ([row("retail", TWO), row("office", ONE)], ONE),
                                 ([target, row("office", ONE), row("food", TWO)], None)):
            checks = OtherUses(references)
            self.assertEqual(checks.screen(current, "retail", LABEL).building, want)
            self.assertIsNone(checks.screen(Result("conflict"), "retail", LABEL).building)
        with self.assertRaises(ValueError):
            OtherUses([target]).screen(current, "census", LABEL)

    def test_osm_can_veto_not_choose(self):
        self.ref.add_support(ONE, "ул. Гора", "12-А")
        self.ref.add_building(TWO, "гр. София, ул. Тест №1", "ул тест 1", False)
        self.ref.outlines.add(parse(LABEL)[0], TWO)
        self.assertEqual(self.ref.review(LABEL), Result("conflict"))
        self.ref.outlines.add(parse(LABEL)[0], ONE)
        self.assertEqual(self.ref.review(LABEL), Result("conflict"))

    def test_qualified_competitor_auxiliary_and_fallback(self):
        self.ref.add_support(ONE, "ул. Гора", "12а")
        self.ref.auxiliary.add(ONE)
        self.assertEqual(self.ref.review(LABEL), Result("use_check"))
        self.ref.auxiliary.clear()
        self.ref.add_building(TWO, STORED + ", вх. А", None, False)
        self.assertEqual(self.ref.review(LABEL), Result("ambiguous"))
        self.ref.add_support(ONE, "ул. Тест", "9")
        self.assertIsNone(self.ref.review("ул. Тест №9").building)
        self.assertIsNone(self.ref.review(LABEL, building_id=ONE).building)

    def test_legacy_conflict_cannot_break_tie(self):
        self.ref.add_building(TWO, None, OLD, False)
        self.ref.add_support(ONE, "ул. Гора", "12а")
        self.assertEqual(self.ref.review(LABEL).status, "ambiguous")

    def test_no_unknown_cadastre_id(self):
        with self.assertRaises(ValueError):
            self.ref.add_building(ONE, STORED, OLD, False)
        with self.assertRaises(ValueError):
            self.ref.add_building("68134.1.1.1.2", STORED, OLD, False)
        with self.assertRaises(ValueError):
            self.ref.add_support(TWO, "ул. Гора", "12а")

    def test_probes_are_not_candidate_labels(self):
        with tempfile.TemporaryDirectory() as tmp:
            ref, osm = Path(tmp) / "registry", Path(tmp) / "map"
            rows = [
                ["dataset", "test"], ["building", ONE, STORED, OLD, False],
                ["building", TWO, None, None, False],
                ["support", ONE, "ул. Гора", "12а"],
                ["unit", "retail", "ул. Гора", "12а", OLD, TWO],
                ["probe", "ул. Гора", "12а", "а", OLD, [ONE, TWO]],
                ["probe", "ул. Гора", "12а", "а", OLD, []],
            ]
            ref.write_text("".join(json.dumps(r) + "\n" for r in rows))
            osm.write_text(json.dumps(["osm_probe", "building", "ул. Гора", "12а", OLD, None, [ONE]]) + "\n")
            data, _ = evaluate(ref, osm)
            results = data["results"]
            self.assertEqual(results["retail"]["all"]["both_required"]["disagree"], 1)
            self.assertNotIn("both_required", results["osm_building_typed"]["all"])
            self.assertEqual(results["census"]["all"]["both_required"]["unverified"], 2)
            self.assertNotIn("agree", results["census"]["all"]["both_required"])
            self.assertEqual(len(results["census"]), 2)  # all + exactly one split for this street

    def test_zone_plausibility_is_not_coordinates(self):
        with tempfile.TemporaryDirectory() as tmp:
            p = Path(tmp) / "input"
            data = [["osm_boundary", "център", 1], ["osm_boundary", "лозенец", 1],
                    ["osm_boundary", "изгрев", 3], ["osm_road", "ул. Гора", ["център"]]]
            p.write_text("".join(json.dumps(r) + "\n" for r in data))
            roads = Roads(p)
            ad = {"district": "Center", "clue": {"kind": "ul", "name": "gora"}}
            self.assertEqual(roads.check(ad), "intersects_typed")
            self.assertEqual(roads.check(dict(ad, district="Лозенец")), "district_disagreement")
            self.assertEqual(roads.check(dict(ad, district="Изгрев")), "district_unresolved")
            self.assertEqual(roads.check(dict(ad, clue={"kind": "bul", "name": "gora"})), "not_attested")
