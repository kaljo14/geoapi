"""Offline regression tests for cohort integrity, metric denominators and leads."""
from datetime import datetime, timedelta, timezone
import json
from pathlib import Path
import tempfile
import unittest

from cohorts import assignment, digest, key, read, shop, validation
from history import health, timeline
from identity import benchmark as hidden_ids
from links import older_floor_check, pairs, temporal
from metrics import compress, expand, fields, score
from projection import expected, payload
from study import anonymize, bind, separate_cards
from triage import registry_flag, review

STAMP = datetime(2026, 12, 30, 12, tzinfo=timezone.utc)


def ad(**kwargs):
    r = dict(source="imot", id="1", market="rent", kind="Shop", raw_kind="Магазин", transaction="rent",
             area="100.00", max_area=None, price="1000.00", price_from=False, period="month", currency="EUR",
             district="Център", url="https://example.test/shop", vat="unknown", floor=None, grouped=False,
             obs_id=7, missing=0, last_seen=STAMP.isoformat(), pin=False, clue=None, location_category="generic")
    return dict(r, **kwargs)


def checked(**kwargs):
    r = dict(source="imot", id="1", obs_id=7, result="matched", group="pilot", rule="imot-commercial-v1",
             checked_at=(STAMP + timedelta(hours=5)).isoformat(), page_location="street",
             ref={"floor": 0, "vat": "not_charged", "street": "ул. Гора"},
             floor={"status": "structured", "value": 0}, vat={"status": "structured", "value": "not_charged"})
    r["panel"] = {"floor": r["floor"], "vat": r["vat"]}
    return dict(r, **kwargs)


class TestQuality(unittest.TestCase):
    def test_historical_pair_diagnostic_changes_no_decisions(self):
        a, b = ad(), ad(source="address", obs_id=8)
        current = {key(a): checked()}
        comparisons = []
        _, leads = pairs([a, b], comparisons=comparisons, supplements=current)
        self.assertEqual(len(leads), 1)
        for level, outcome in ((0, "extra_agree"), (1, "extra_differ"), (None, "still_unknown")):
            counts = older_floor_check([a, dict(b, floor=level)], comparisons, current)
            self.assertEqual(counts["consistent"][outcome], 1)
            self.assertNotIn("supported", counts)
            self.assertEqual(pairs([a, b], supplements=current)[1], leads)
            self.assertIsNone(b["floor"])
        changed = older_floor_check([a, dict(b, floor=0, price="900")], comparisons, current)
        self.assertEqual(changed["consistent"]["same_terms_on_both"], 0)
        with self.assertRaises(ValueError):
            older_floor_check([a, b], comparisons, {key(a): checked(obs_id=99)})

    def test_registered_type_disagreement_is_preserved(self):
        stored = ad(location_category="building", registry_road="бул гора")
        for heading, outcome in ((None, "building_no_heading"), ("ул. Гора", "building_road_type_conflict"),
                                 ("бул. Друга", "building_road_name_conflict"), ("булевард Гора", None)):
            self.assertEqual(registry_flag(stored, checked(header=heading)), outcome)
        self.assertIsNone(registry_flag(dict(stored, location_category="stale"), checked(header="ул. Гора")))

    def test_card_sample_stays_out_of_full_payload_cohort(self):
        ad1 = ad()
        evidence = checked()
        card = dict(source="imot", id="1", detail="matched", obs_id=7, checked_at=evidence["checked_at"],
                    saved=None, saved_vat="unknown", ref=evidence["ref"],
                    checked_floor=evidence["floor"], checked_vat=evidence["vat"])
        self.assertIsNone(separate_cards([ad1], [card], {key(card): evidence}))
        self.assertIsNone(separate_cards([ad1], [dict(card, detail="unavailable")], {}))
        case, = expand(separate_cards([ad1], [card], {}))
        self.assertEqual(fields(case, "undisputed_structured"), (0, "not_charged"))
        for bad in (dict(card, saved=0), dict(card, obs_id=8), dict(card, checked_at="2025-01-01T10:00:00Z")):
            with self.assertRaises(ValueError):
                separate_cards([ad1], [bad], {})

    def test_pilot_filters_are_inclusive(self):
        self.assertTrue(shop(ad(area="150", price="2000")))
        self.assertTrue(shop(ad(area="45", max_area="51")))
        for change in ({"area": "151"}, {"area": "49"}, {"price": None}, {"price": "2000.01"},
                       {"market": "sale"}, {"kind": "Office"}):
            self.assertFalse(shop(ad(**change)))

    def test_selection_and_identity(self):
        raw = [ad(), ad(id="2", missing=1), ad(id="3", kind="Склад"), ad(source="address")]
        self.assertEqual(digest(raw), digest(list(reversed(raw))))
        self.assertEqual(assignment(raw)["pilot"], [raw[0]])
        self.assertEqual(assignment(raw)["rent_control"], [raw[2]])
        self.assertNotEqual(digest(raw[:1]), digest(raw[-1:]))
        self.assertFalse(any(validation(raw, []).values()))
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "offers"
            path.write_text(json.dumps(raw[0]) + "\n" + json.dumps(raw[0]) + "\n")
            with self.assertRaises(ValueError):
                read(path)

    def test_strict_bound_observation(self):
        self.assertEqual(bind([ad()], [checked()], require_panel=True)[key(ad())], checked())
        for entries in ([], [checked(), checked()], [checked(obs_id=8)], [checked(id="2")],
                        [checked(checked_at=(STAMP - timedelta(seconds=1)).isoformat())],
                        [checked(checked_at=(STAMP + timedelta(days=8)).isoformat())],
                        [checked(result="unavailable")], [checked(group="other")], [checked(rule="unknown")],
                        [checked(floor={"status": "structured", "value": False})],
                        [checked(floor={"status": "conflict", "value": 1})],
                        [checked(vat={"status": "structured", "value": "unknown"})],
                        [checked(vat={"status": "absent", "raw": "private"})]):
            with self.assertRaises(ValueError):
                bind([ad()], entries)
        for change in ({"currency": "USD"}, {"price_from": True}, {"max_area": "135"}, {"period": "week"}):
            with self.assertRaises(ValueError):
                bind([ad(**change)], [checked()])

    def test_clear_labels_missing_and_wrong(self):
        out = score([(0, 0), (False, 0), (2, 1), (None, 4), (7, None), (None, None)])
        self.assertEqual([out[s] for s in ("n", "labelled", "predictions", "exact", "wrong", "missed", "unsupported")],
                         [6, 4, 4, 1, 2, 1, 1])
        self.assertIsNone(score([(1, None)])["agreement_on_labelled_predictions"])
        self.assertIsNone(score([])["coverage"])

    def test_missing_cannot_be_filled_from_conflicting_or_text_only_fields(self):
        note = checked(vat={"status": "conflict"}, floor={"status": "text", "value": 0})
        r = anonymize(ad(vat="excluded"), {}, note)
        self.assertEqual(fields(r, "saved"), (None, "excluded"))
        self.assertEqual(fields(r, "with_text"), (0, "excluded"))
        self.assertEqual(fields(r, "screened"), (0, None))
        self.assertEqual(fields(r, "undisputed_structured"), (None, None))
        self.assertEqual(fields(anonymize(ad(), {}, checked()), "panel_binary"), (0, None))
        self.assertEqual(fields(anonymize(ad(), {}, checked()), "panel_treatment"), (0, "not_charged"))
        self.assertEqual(fields(anonymize(ad(floor=1), {}, checked()), "undisputed_structured"), (None, "not_charged"))
        self.assertEqual(expected(ad(floor=1), checked()["floor"], "floor"), {"status": "conflict"})
        with self.assertRaises(ValueError):
            payload(ad(), checked(obs_id=1))

    def test_frequency_table_preserves_counts_but_no_identity(self):
        record = anonymize(ad(), {}, checked())
        table = compress([record, record])
        self.assertEqual(list(expand(table)), [record] * 2)
        self.assertTrue({"id", "source", "obs_id", "area", "price", "url", "district"}.isdisjoint(table["columns"]))
        self.assertNotIn("Гора", json.dumps(table, ensure_ascii=False))
        for bad in ({"columns": ["count", "a", "a"], "cells": []},
                    {"columns": ["count", "a"], "cells": [[True, 1]]},
                    {"columns": ["count", "a"], "cells": [[1]]}):
            with self.assertRaises(ValueError):
                list(expand(bad))

    def test_cross_portal_ambiguity_and_weak_evidence(self):
        a, b = ad(), ad(source="address", district="Center", floor=0)
        counts, leads = pairs([a, b])
        self.assertEqual(counts["pilot"]["veto_only"], 1)
        self.assertFalse(leads[0]["extra_agreement"])
        self.assertNotIn("url", leads[0]["observations"][0])
        self.assertEqual(pairs([a, b, ad(source="home2u")])[1], [])
        self.assertEqual(pairs([a, dict(b, floor=2)], supplements={key(a): checked()})[1], [])
        self.assertEqual(pairs([a, b], supplements={key(a): checked(vat={"status": "conflict"})})[1], [])
        data, leads = pairs([a, b], supplements={key(a): checked()})
        self.assertEqual(data["pilot"]["veto_vat_asymmetry"], 1)
        self.assertEqual(data["pilot"]["veto_only"], 0)
        self.assertTrue(leads[0]["known_floor_equal"])
        self.assertFalse(leads[0]["same_vat_before_and_after"])
        self.assertEqual(pairs([ad(vat="included"), ad(source="address")],
                               supplements={key(a): checked()})[1], [])

    def test_pseudo_identity_and_forced_mismatches(self):
        a = ad(floor=0, vat="included", clue={"kind": "ul", "name": "gora"})
        b = dict(a, id="2", url="same URLs must not count")
        c = dict(a, id="3", url="other", price="1500.0", vat="unknown", floor=None)
        d = dict(c, id="4")
        result = hidden_ids([a, b, c], [a, b, d])["pilot"]
        self.assertEqual(result["same_id_present"], 2)
        stage = result["stages"]["exact"]
        self.assertEqual(stage["mutual"], 1)
        self.assertEqual(stage["wrong_id_when_absent"], 1)
        self.assertEqual(stage["wrong_id_if_all_true_edges_removed"], 3)
        self.assertEqual(result["stages"]["supported"]["mutual"], 0)
        unique = hidden_ids([a], [b])["all"]["stages"]["same_street"]
        self.assertEqual(unique["wrong_id"], 1)
        self.assertIsNone(unique["recall_of_present_ids"])
        opposite = dict(a, source="other")
        self.assertEqual(hidden_ids([a], [opposite])["all"]["stages"]["exact"]["mutual"], 0)

    def test_same_terms_do_not_override_scope_or_far_pins(self):
        for change in ({"missing": 1}, {"grouped": True}, {"price_from": True}, {"max_area": "110"},
                       {"district": "Младост 1А"}, {"currency": "USD"}, {"period": "total"}, {"source": "imot"}):
            self.assertEqual(pairs([ad(), dict(ad(source="address"), **change)])[1], [])
        self.assertEqual(pairs([ad(district="Sofia"), ad(source="address", district="Sofia")])[1], [])
        self.assertEqual(pairs([ad(pin=True, lat=42.7, lng=23.3),
                                ad(source="address", pin=True, lat=42.75, lng=23.4)])[1], [])
        self.assertEqual(pairs([ad(), ad(source="address", price="1000.01")])[1], [])

    def test_triage_keeps_identity_and_flags_only(self):
        flagged = ad(pin=True)
        claim, = review([flagged], [], {}, None, pin_issues={key(flagged)})
        self.assertIn("portal_pin_conflict", claim["reasons"])
        self.assertIn("confirm_pin_precision", claim["reasons"])
        self.assertNotIn("lng", claim)
        item = checked(floor={"status": "text", "value": 0}, page_location="building")
        entry, = review([ad(floor=1)], [], {key(item): item}, None)
        self.assertIn("floor_conflict", entry["reasons"])
        self.assertIn("verify_building", entry["reasons"])
        self.assertNotIn("value", json.dumps(entry))
        self.assertTrue({"area", "price", "lat", "ref", "url"}.isdisjoint(entry))
        entry, = review([ad()], [[ad(floor=0)]], {}, None)
        self.assertIn("floor_previous_only", entry["reasons"])
        self.assertEqual(entry["fields"]["floor"], "unchecked")
        with self.assertRaises(ValueError):
            list(review([ad(obs_id=8)], [], {key(item): item}, None))

    def test_history_is_evidence_only(self):
        now = ad()
        delta = temporal([ad(floor=0)], [now])
        self.assertEqual(delta["pilot"]["floor_previous_only"], 1)
        self.assertIsNone(now["floor"])
        self.assertEqual(temporal([ad(floor=0, price="999.00")], [now])["all"]["changed_or_missed"], 1)

    def test_membership_and_exact_observation_required(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "data"
            run = dict(source="imot", state="complete", observed="A", at="A", reconciled=True, manifest=1,
                       unique=1, reused=0)
            path.write_text("{}\n" + json.dumps(run) + "\n" + json.dumps(dict(run, observed="B", reconciled=False)))
            _, sound = health(path)
            line = json.dumps(["imot", "1", 6, "Shop", None, None, None, "unknown", None, ["A", "B"]]) + "\n"
            path.write_text(line)
            report = timeline(path, sound, [ad()], {key(ad()): checked()})
            self.assertEqual(len(report), 1)
            self.assertEqual(report[0]["still_current"], 0)
            self.assertNotIn("comparison_subset", report[0])
            path.write_text(line * 2)
            with self.assertRaises(ValueError):
                timeline(path, sound, [ad()], {})
