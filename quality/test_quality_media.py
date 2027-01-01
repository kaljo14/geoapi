"""Synthetic tests for the saved-reference study. No URL or image needed."""
import io
import json
from pathlib import Path
import tempfile
import unittest

from media import RULES, across_dates, compare, cross, inventory, run, tokens


def row(i, source="imot", serial=None, at="2026-03-01T10:00:00+00:00"):
    return dict(obs_id=i, source=source, id=serial or str(i), observed_at=at, market="rent",
                kind="Shop", district="Център", area="51", price="570", currency="EUR", period="month",
                missing=0, grouped=False, price_from=False, max_area=None, transaction="rent")


def record(i, embedded=False, tag="a"):
    return [i, "imot", str(i), embedded, [tag * 64 if tag else None] * len(RULES)]


class SavedReferenceTests(unittest.TestCase):
    def test_require_complete_observation_bound_stream(self):
        rows = inventory([row(1), row(2)])
        photo = record(1)
        empty = record(2, None, None)
        for data in ([photo], [photo, empty, empty], [photo, empty, record(2)],
                     [photo, record(2), empty], [photo, record(2, None)],
                     [photo, record(2, tag="x")], [photo, empty, photo],
                     [photo, [2, "imot", "wrong", False, photo[-1]]]):
            with self.assertRaises(ValueError):
                tokens(rows, data)
        result = tokens(rows, [photo, empty])
        self.assertEqual(len(result["all"]["literal"]), 1)

    def test_embedded_id_is_removed_per_reference_before_linking(self):
        groups = tokens(inventory([row(1)]), [record(1, True), record(1, False, "b")])
        self.assertEqual(len(groups["all"]["literal"]), 2)
        self.assertEqual(groups["without_id_in_path"]["literal"], {"b" * 64: {1}})

    def test_do_not_count_intra_portal_or_number_of_references_as_pairs(self):
        rows = inventory([row(1), row(2, "imot_sale"), row(3, "address")])
        groups = {"x": {1, 2}, "y": {1, 2, 3}, "z": {1, 3}}
        rows[2].update(market="sale", transaction="sale", period="total")
        rows[3].update(district="Center")
        checked = cross(rows, groups)
        self.assertEqual(checked["shared_keys"], 3)
        self.assertEqual(checked["cross_portal_keys"], 2)
        self.assertEqual(checked["cross_portal_pairs"], 2)
        self.assertEqual(checked["max_shared_keys"], 2)
        self.assertEqual(checked["same_price"], 1)
        self.assertEqual(checked["comparable_within_5pct"], 1)

    def test_true_match_removed_before_reciprocal_uniqueness(self):
        before = inventory([row(1), row(2)])
        after = inventory([row(3, serial="1"), row(4, serial="2"), row(5, "imot_sale")])
        earlier = {"x": {1}, "y": {2}}
        latest = {"x": {3, 5}, "y": {3, 4}}
        both = compare(before, after, earlier, latest, exclude=False)
        self.assertEqual(both["any_candidate"], 2)
        self.assertEqual(both["proposals"], 0)
        self.assertIsNone(both["precision"])
        neg = compare(before, after, earlier, latest, exclude=True)
        self.assertEqual(neg["proposals"], 1)
        self.assertEqual(neg["wrong"], 1)
        self.assertEqual(neg["absent_false_positive_rate"], 0.5)
        self.assertIsNone(neg["recall"])

    def test_across_dates_counts_an_ad_once_and_considers_each_date(self):
        then = inventory([row(1), row(2, "address")])
        now = inventory([row(3, serial="1"), row(4, "address", "2")])
        now[3]["area"] = "500"
        then[2]["price"] = "2000"
        data = {"early": (then, {"all": {"stem": {"x": {1}, "z": {1}}}}),
                "quality": (now, {"all": {"stem": {"x": {3, 4}, "z": {4}}}})}
        self.assertEqual(across_dates(data, "stem"), {"cross_portal_keys": 2, "cross_portal_pairs": 1,
                                                       "within_5pct_any_dates": 1})

    def test_stream_requires_delimiters_and_does_not_export_tokens(self):
        with tempfile.TemporaryDirectory() as name:
            path = Path(name)
            (path / "quality.v2.jsonl").write_text(json.dumps(row(1)) + "\n")
            stream = "".join(json.dumps(r) + "\n" for r in (["backup", "quality"], record(1)))
            with self.assertRaises(ValueError):
                run(path, io.StringIO(stream))
            report = run(path, io.StringIO(stream + '["end"]\n'))
            self.assertNotIn("a" * 64, json.dumps(report))
            self.assertEqual(report["transfers"], 0)
            self.assertIsNone(report["cross_portal_unit_accuracy"])
