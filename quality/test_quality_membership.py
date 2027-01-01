"""Synthetic continued, missed, changed and withdrawn offers only."""
from copy import deepcopy
from datetime import datetime, timedelta, timezone
from itertools import combinations
import unittest

from membership import Snapshot, compare, limits, prefix, withdrawal_starts


def sample(middle_checkpoint=False):
    """Three ads. One miss, a return without a change, then a different miss."""
    s = Snapshot()
    dates = [f"2022-01-0{i+1}T12:00:00+00:00" for i in range(3)]
    for i in range(2 if middle_checkpoint else 3):
        counts = dict(new=3 if not i else 0, missing=int(bool(i)), withdrawn=0, relisted=0,
                      total=2 if i else 3)
        s.append("run", str(i), "imot", dates[i], "scope", "version", counts["total"], counts, "r" + str(i))
    for k in (1, 2, 3):
        s.append("direct", "0", "imot", dates[0], k, str(k), "h" + str(k))
        s.append("event", "0", k, "new")
    # The third ad is seen at scan 1 but gets a fresh observation at scan 2.
    if not middle_checkpoint:
        s.append("direct", "2", "imot", dates[2], 4, "3", "h4")
        s.append("reuse", "2", [1])
    i = 1 if middle_checkpoint else 2
    for k in (1, 2, 3):
        missed = k == i
        obs = 4 if k == 3 and i == 2 else k
        s.append("clock", "imot", str(k), obs, str(i), "active", dates[i - int(missed)],
                 dates[i] if missed else None, int(missed))
    return s


def analyse(main, earlier=None):
    snaps = {"quality": main}
    if earlier:
        snaps["early"] = earlier
    records = []
    results = compare(snaps, {"commercial": {1, 2}}, records)
    return results["sources"]["imot"], records


class MembershipTests(unittest.TestCase):
    def test_only_original_checkpoint_closes_the_gap(self):
        main = sample()
        result, rows = analyse(main)
        self.assertEqual(rows, [])
        self.assertEqual(result["history"][0]["bounds"]["clocks"]["commercial"], [1, 2])
        result, rows = analyse(main, sample(True))
        self.assertEqual(rows[0]["proof"], "checkpoint")
        self.assertEqual(rows[0]["members"], [2, 3])
        self.assertEqual(result["history"][0]["bounds"]["clocks"]["commercial"], [1, 1])
        self.assertEqual(result["masked_scans"]["clocks"]["confirmed"], 2)

    def test_manifest_minus_consecutive_misses(self):
        main = sample()
        # The second offer was absent on both scans. Nothing else can be absent.
        main.clocks["imot"]["2"][3:] = ["2022-01-01T12:00:00+00:00", "2022-01-02T12:00:00+00:00", 2]
        _, rows = analyse(main)
        self.assertEqual(rows[0]["proof"], "clocks")
        self.assertEqual(rows[0]["members"], [1, 3])

    def test_divergent_backup_and_partial_overlap(self):
        main, early = sample(), sample(True)
        divergent = deepcopy(early)
        divergent.runs = {"elsewhere": early.runs["0"]}
        self.assertFalse(prefix(main, divergent)["compatible"])
        for change in ("observations", "manifest", "time", "partial"):
            wrong = deepcopy(early)
            if change == "observations":
                wrong.observations[3] = ("3", "different")
            elif change == "manifest":
                wrong.runs["0"].signature = "different"
            elif change == "time":
                wrong.clocks["imot"]["1"][3] = wrong.runs["1"].stamp
            else:
                del wrong.runs["0"]
            with self.subTest(change=change), self.assertRaises(ValueError):
                analyse(main, wrong)

    def test_reject_incomplete_and_superseded_labels(self):
        for ids in ([], [3], [4], [1, 2]):
            bad = sample()
            bad.runs["2"].reuse = set(ids)
            with self.subTest(ids=ids), self.assertRaises(ValueError):
                analyse(bad)
        bad = sample()
        bad.clocks["imot"]["3"][0] = 3
        with self.assertRaises(ValueError):
            analyse(bad)
        with self.assertRaises(ValueError):
            sample().append("reuse", "1", [1, 1])

    def test_minimum_misses_and_elapsed_time(self):
        origin = datetime(2026, 12, 1, tzinfo=timezone.utc)
        for hours in ((0, 3, 5, 6, 27), (0, 1, 13, 16, 25), (0, 1, 50, 90, 150), (0, 11, 12, 31, 32, 57)):
            times = [origin + timedelta(hours=h) for h in hours]
            for i in range(1, len(times)):
                actual = set(withdrawal_starts(times, i))
                expected = set()
                for start in range(1, i + 1):
                    end = next((t for t in range(start, len(times)) if
                                t - start >= 2 and times[t] - times[start] >= timedelta(days=1)), None)
                    if end == i:
                        expected.add(start)
                self.assertEqual(actual, expected)
        times = [origin + timedelta(seconds=t) for t in (0, 1, 43000, 86401)]
        self.assertEqual(list(withdrawal_starts(times, 3)), [1])
        times[-1] -= timedelta(microseconds=1)
        self.assertEqual(list(withdrawal_starts(times, 3)), [])

    def test_count_ranges_agree_with_every_feasible_subset(self):
        possible = set(range(7))
        for required in (set(), {0}, {1, 3, 4}, possible):
            for n in range(len(required), len(possible) + 1):
                for group in (set(), {0, 1, 2}, {3, 5}, possible):
                    counts = [len(set(option) & group) for option in combinations(possible, n)
                              if required <= set(option)]
                    self.assertEqual(limits(n, required, possible, group), [min(counts), max(counts)])
