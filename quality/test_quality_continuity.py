"""Only invented observation IDs, no database or network."""
from datetime import datetime
import json
import unittest

from continuity import Event, address_history, histories, prior, sql, trials


def at(day):
    return datetime.fromisoformat(f"2026-03-{day:02d}T12:00:00+00:00")


def row(**kwargs):
    return dict({"obs_id": 3, "id": "test", "source": "address", "observed_at": at(12).isoformat(),
                 "last_seen": at(13).isoformat(), "floor": 0, "geo_source": "search_api", "vat": "unknown",
                 "pin": True, "missing": 0}, **kwargs)


def event(obs, day, value, terms=1):
    return Event(obs, at(day), value, None, "search_api", terms, 1, 1)


def lines(events):
    return [json.dumps([3, e.observation, "address", "test", e.at.isoformat(), e.floor, "unknown",
                        e.source, e.terms, e.position, e.except_floor]) for e in events]


class ContinuityTests(unittest.TestCase):
    def test_blind_last_including_zero(self):
        ledger = histories([row()], lines([event(1, 7, None), event(2, 8, 0), event(3, 12, 0)]))
        values = prior(ledger[3], "floor", row())
        self.assertEqual(values, dict(prior_known=0, stable=0, at_observation=0, recent=0, repeated=None))
        self.assertEqual(trials([row()], ledger)["floor"]["masked_latest"]["recent"]["exact"], 1)
        self.assertEqual(address_history([row()], ledger)["changes"][0]["added_on_pinned"], 1)
        self.assertIsNone(prior([event(3, 12, 0)], "floor", row())["prior_known"])

    def test_distinct_days_and_last_seen(self):
        events = [event(1, 6, 2), event(2, 7, 2), event(3, 12, 0)]
        self.assertEqual(prior(events, "floor", row())["repeated"], 2)
        self.assertIsNone(prior(events, "floor", row(last_seen=at(15).isoformat()))["recent"])
        self.assertEqual(prior(events, "floor", row(last_seen=at(15).isoformat()))["at_observation"], 2)
        self.assertIsNone(prior(events, "floor", row(missing=1))["stable"])
        self.assertEqual(trials([row()], {3: events})["floor"]["masked_latest"]["stable"]["wrong"], 1)

    def test_contradiction_or_changed_terms(self):
        for first in (event(1, 7, 0), event(1, 7, 2, terms=2)):
            values = prior([first, event(2, 8, 2), event(3, 12, 0)], "floor", row())
            self.assertEqual(values, dict(prior_known=2, stable=None, at_observation=None, recent=None, repeated=None))

    def test_reject_duplicate_misordered_or_wrong_history(self):
        source = lines([event(2, 7, 0), event(3, 12, 0)])
        for records in ([], source[:1], source[::-1], source + source):
            with self.assertRaises(ValueError):
                histories([row()], records)
        for changed in (row(source="other"), row(id="other"), row(floor=1), row(pin=False)):
            with self.assertRaises(ValueError):
                histories([changed], source)

    def test_restrict_query_to_positive_integer_keys(self):
        self.assertIn("ARRAY[3]", sql([row()]))
        for bad in ([], [row(), row()], [row(obs_id=False)], [row(obs_id="3")]):
            with self.assertRaises(ValueError):
                sql(bad)
