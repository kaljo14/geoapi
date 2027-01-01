"""Synthetic controls for paired time, grouping and missing-candidate bias."""
from decimal import Decimal
import io
import json
from pathlib import Path
import tempfile
import unittest

from address import Result, consensus
from combined import combine
from explorer import compare_challenges, decisions
from mirrors import copy_sets
from overture import place_key, validated
from reading import compare, frozen
from units import Unit, challenge, judge, run


class BackupComparison(unittest.TestCase):
    header = b"COPY public.adres_locations (id, value) FROM stdin;\n"
    rows = (b"1\tone\n", b"2\ttwo\n")
    end = b"\\.\n"

    def test_require_exact_columns_and_multiset_but_ignore_order(self):
        def table(rows, header=self.header):
            return copy_sets(header + b"".join(rows) + self.end, ("adres_locations",))

        reference = table(self.rows)
        self.assertEqual(reference["adres_locations"][0], 2)
        self.assertEqual(reference, table(reversed(self.rows)))
        self.assertNotEqual(reference, table(self.rows * 2))
        self.assertNotEqual(reference, table(self.rows[:1] * 2))
        self.assertNotEqual(reference, table(self.rows, self.header.replace(b"value", b"amount")))
        self.assertEqual(table(())["adres_locations"][0], 0)

    def test_reject_incomplete_unknown_or_duplicate_tables(self):
        prefix = self.header + self.rows[0]
        complete = prefix + self.end
        for data in (prefix, prefix + complete, complete * 2, complete.replace(b"adres_locations", b"other")):
            with self.assertRaises(ValueError):
                copy_sets(data, ("adres_locations",))


class CoverageControls(unittest.TestCase):
    def test_synthetic_decision_denominators(self):
        trial = decisions({"one_TP": 6, "two_FP": 2, "one_TN": 2, "three_FN": 2})
        self.assertEqual(trial["cases"], 12)
        self.assertEqual(trial["assertion_coverage"], 0.666667)
        self.assertEqual(trial["decision_accuracy"], 0.666667)
        self.assertEqual(trial["precision"], 0.75)
        self.assertEqual(trial["recall"], 0.75)
        self.assertEqual(trial["false_positive_rate"], 0.5)
        self.assertIsNone(decisions({"one": {"TN": 4}})["precision"])
        with self.assertRaises(ValueError):
            decisions({"unexpected": 1})

    def test_no_invented_predecessor_and_fixed_test_population(self):
        trial = json.loads((Path(__file__).parent / "results/regressions.json").read_text())
        report = compare_challenges(trial)
        self.assertIsNone(report["new_fields_only"]["before"])
        self.assertEqual(report["reviewer"]["before"]["FP"], 25)
        self.assertEqual(report["reviewer"]["after"]["FN"], 2)
        trial["terms"]["after"]["floor_FP"] = 1
        with self.assertRaises(ValueError):
            compare_challenges(trial)

    def test_blind_context_scores_match_frozen_inputs(self):
        baseline = Path(__file__).parent / "results/reading.json"
        self.assertEqual(compare(frozen()), json.loads(baseline.read_text()))

    def test_strictly_newer_checks_replace_including_failures(self):
        first = {"checked_at": "2026-12-31T02:00:00+00:00", "obs_id": 12, "result": "matched"}
        last = dict(first, checked_at="2026-12-31T02:35:00+00:00", result="unavailable")
        for invalid in [first, dict(last, obs_id=4), dict(last, checked_at="2026-12-31T03:00:00+02:00")]:
            with self.assertRaises(ValueError):
                combine({"key": first}, {"key": invalid}, repeat=True)
        with self.assertRaises(ValueError):
            combine({"key": first}, {"key": last}, repeat=False)
        cohort = {"key": first}
        combine(cohort, {"key": last}, repeat=True)
        self.assertEqual(cohort["key"]["result"], "unavailable")

    def test_contradictory_and_unanchored_spelling_groups_do_not_vote(self):
        good = Result("review", "A")
        a = ("holdout", "A", {"cli": good})
        self.assertEqual(consensus([a, a]), a)
        for other in ("B", None):
            self.assertEqual(consensus([a, ("holdout", other, a[2])]), ("holdout", None, a[2]))
        self.assertIsNone(consensus([a, ("holdout", "A", {"cli": Result("none")})])[2]["cli"].building)
        with self.assertRaises(ValueError):
            consensus([a, ("development", "A", a[2])])

    def test_reference_scope_and_fingerprint(self):
        sample = {"locality": "София", "country": "BG", "freeform": "ул. Гора 12а"}
        self.assertEqual(place_key([sample])[0], "typed")
        for item in ([], [sample, sample], [dict(sample, country="SE")], [dict(sample, locality="Варна")],
                     [dict(sample, freeform="ул. Гора 12а, вх. 1")]):
            self.assertIsNone(place_key(item)[1])
        with tempfile.TemporaryDirectory() as d:
            path = Path(d) / "places.jsonl"
            path.write_text('{"release":"unexpected"}')
            with self.assertRaisesRegex(ValueError, "unrecognised"):
                validated(path)

    def test_identical_units_are_independent_candidates(self):
        a, b = [Unit.parse("retail", "40.00", "0") for _ in range(2)]
        for choice in challenge([a, b], "retail", 0, Decimal(40)).values():
            self.assertIn(judge(choice, a), ("ambiguous", "none"))
        for choice in challenge([b], "retail", 0, Decimal(40)).values():
            self.assertEqual(judge(choice, a), "wrong")

    def test_rounding_missing_areas_and_floor_numbering(self):
        a = Unit.parse("retail", "10.40", "0")
        b = Unit.parse("retail", "10.02", "0")
        outcome = challenge([a, b], "retail", 0, Decimal(10))
        self.assertEqual(judge(outcome["also_level"], a), "wrong")
        self.assertEqual(judge(outcome["rounded_window"], a), "ambiguous")
        self.assertEqual(judge(challenge([a], "retail", 0, Decimal(10))["rounded_buffer"], a), "same")
        for extra in [Unit.parse("office", None, "1"), Unit.parse("office", "10.6", "0, -1")]:
            self.assertEqual(challenge([a, extra], "retail", 0, Decimal(10))["rounded_buffer"], [])

    def test_holdout_is_the_whole_building(self):
        rows = ['[1,true,"retail","55.4","0"]', '[1,true,null,null,"-1, 0"]']
        self.assertEqual(run(iter(rows))["holdout"]["population"]["all_units"], 2)
        for case in ([], [rows[0], rows[1].replace("true", "false")], [rows[0].replace("[1", "[2")]):
            with self.assertRaises(ValueError):
                run(io.StringIO("\n".join(case)))

    def test_unit_exclusions_do_not_double_count_missing_areas(self):
        population = run(iter([
            '[1,true,"retail","55.4","0"]', '[1,true,"retail",null,"-1, 0"]',
            '[1,true,"office","44","0, 1"]', '[1,true,"office","0.1","0"]',
        ]))["all"]["population"]
        self.assertEqual(population["commercial"], 4)
        self.assertEqual(population["multilevel"], 2)
        for key in ("missing_area", "missing_area_and_multilevel", "known_area_multilevel",
                    "below_rounding_threshold", "probes"):
            self.assertEqual(population[key], 1)
