"""Only invented observations, checks and decisions. No third-party data."""
import csv
from io import StringIO
import json
from pathlib import Path
import tempfile
import unittest

from adjudicate import binary, frame, labels, summarize, template
from check import differences, digest, references
from cohorts import key
from test_quality_ledger import ad, checked

DATE = "2021-08-03T22:00:00+00:00"


class VerificationTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.directory = Path(tmp.name) / "blind"
        a = ad(last_seen=DATE, clue={"kind": "ul", "name": "testova"})
        b = ad(last_seen=DATE, obs_id=8, source="address", pin=True, floor=2)
        c = ad(last_seen=DATE, obs_id=9, source="home2u", price="990.00")
        self.cases = frame([a, b, c], {key(a): checked()}, [
            dict(a, reasons=[]), dict(b, reasons=["portal_pin_conflict"])])
        template(self.directory, self.cases)

    def test_blind_frame_includes_withheld_examples(self):
        self.assertEqual(len(self.cases["pairs"]), 3)
        score = summarize(self.cases, self.directory)
        self.assertEqual(score["pairs"]["isolated"]["unlabelled_selected"], 1)
        self.assertEqual(score["pairs"]["consistent"]["unlabelled_withheld"], 3)
        self.assertEqual(score["pins"]["screened"]["unlabelled_withheld"], 1)
        self.assertIsNone(score["pairs"]["exact"]["precision"])
        self.assertIsNone(score["all"]["saved"]["floor"]["agreement_on_labelled_predictions"])
        self.assertEqual(score["control"]["saved"]["vat"]["n"], 1)
        for ref in map(json.loads, (self.directory / "lookup.jsonl").read_text().splitlines()):
            self.assertEqual(set(ref), {"case", "form", "observations"})
            for item in ref["observations"]:
                self.assertEqual(set(item), {"source", "id", "obs_id", "last_seen"})
        with self.assertRaises(FileExistsError):
            template(self.directory, self.cases)

    def test_real_zero_not_blank_and_wrong_reader_counted(self):
        path = self.directory / "offers.csv"
        header, *rows = csv.reader(path.read_text().splitlines())
        for row in rows:
            if self.cases["offers"][row[0]][0][0]["source"] == "imot":
                row[1:] = ["yes", "signed_terms", "2021-08-04", "0", "excluded", "bul"]
        with path.open("w", newline="") as out:
            csv.writer(out).writerows([header, *reversed(rows)])
        result = summarize(self.cases, self.directory)["all"]
        self.assertEqual(result["saved"]["floor"]["missed"], 1)
        after = result["undisputed_structured"]
        self.assertEqual(after["floor"]["exact"], 1)
        self.assertEqual(after["vat"]["wrong"], 1)
        self.assertEqual(after["road_type"]["wrong"], 1)
        self.assertEqual(after["floor"]["unsupported"], 1)

    def test_refuse_substitution_or_invalid_or_undated_answer(self):
        first, *rows = (self.directory / "offers.csv").read_text().splitlines()
        code = rows[0].split(",")[0]
        for tail in ["yes,signed_terms,2021-08-04,0,unknown,ul", "yes,signed_terms,2021-08-04,-0,,",
                     "yes,premises_check,2021-08-01,0,,", "no,official_record,2021-08-04,0,,",
                     "yes,listing,2021-08-04,0,,", "yes,signed_terms,2999-01-01,0,,", ",,,0,,",
                     "yes,owner_confirmation,2021-08-04,0,,ul-testova-3"]:
            with self.subTest(tail=tail), self.assertRaises(ValueError):
                labels(StringIO("\n".join([first, code + "," + tail, *rows[1:]])), "offers", self.cases["offers"])
        for changed in [rows[:-1], [rows[1], *rows[1:]], ["bad,,,,,,", *rows[1:]]]:
            with self.assertRaises(ValueError):
                labels(StringIO("\n".join([first, *changed])), "offers", self.cases["offers"])
        path = self.directory / "lookup.jsonl"
        path.write_text(path.read_text().replace('"obs_id": 7', '"obs_id": 70'))
        with self.assertRaises(ValueError):
            summarize(self.cases, self.directory)

    def test_distinguish_abstention_from_negative(self):
        out = binary([(False, False), (True, False), (True, True), (True, True), (False, None),
                      (False, True), (True, None)])
        self.assertEqual(out["accuracy"], 0.6)
        self.assertEqual(out["false_positive_rate"], 0.5)
        self.assertEqual(out["precision"], 0.666667)
        self.assertEqual(out["recall"], 0.666667)
        self.assertEqual(out["unlabelled_selected"], 1)
        self.assertEqual(out["unlabelled_withheld"], 1)


class ReplayTests(unittest.TestCase):
    def test_inputs_outputs_and_private_intermediates(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            run = root / "replay"
            (run / "checks").mkdir(parents=True)
            (root / "inputs").mkdir()
            (run / "checks/page.jsonl").write_text("one")
            checksum = digest(run / "checks/page.jsonl")
            for path in (root, run):
                (path / "results").mkdir()
                (path / "results/output.json").write_text("{}")
            for path in (root / "inputs", run):
                (path / "inputs.json").write_text(json.dumps({"page": {"sha256": checksum}}))
                (path / "snapshots.sha256").write_text("snapshots")
                (path / "references.sha256").write_text("references")
            for name in ("queues", "derived"):
                (root / "inputs" / (name + ".sha256")).write_text(checksum + "  " + name)
                (run / name).write_text("one")
            self.assertEqual(list(differences(run, expected=root)), [])
            self.assertEqual(list(references({"PBF": run / "derived"})), [checksum + "  Sofia.osm.pbf"])
            (run / "derived").unlink()
            (run / "derived").symlink_to(run / "queues")
            (run / "checks/page.jsonl").write_text("two")
            (run / "results/other.json").write_text("{}")
            (run / "results/output.json").unlink()
            (run / "queues").unlink()
            (run / "references.sha256").unlink()
            self.assertEqual(set(differences(run, expected=root)),
                             {"checks/page", "derived", "queues", "result set", "results/output.json", "references.sha256"})
            with self.assertRaises(SystemExit):
                list(references({"PBF": run / "derived"}))
