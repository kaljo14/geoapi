"""Audit missing source-scan membership without updating historical offers.

Input is the private stream from membership.sql. Compare whole backup prefixes
before carrying clocks across databases. Reuse IDs are *labels* for testing,
never predictors. Preserve unattributed positions as intervals.
"""
import argparse
from bisect import bisect_right
from collections import Counter, defaultdict
from dataclasses import dataclass, field
from datetime import datetime, timedelta
from decimal import Decimal
import json
import os
from pathlib import Path
import sys

from cohorts import read
from history import timeline
from metrics import BINARY, ratio, render


def require(ok, message):
    if not ok:
        raise ValueError(message)


@dataclass
class Scan:
    uuid: str
    source: str
    stamp: str
    scope: str
    parser: str
    size: int
    counts: dict
    signature: str
    direct: set = field(default_factory=set)
    events: dict = field(default_factory=lambda: defaultdict(set))
    reuse: set | None = None

    def labels(self):
        if self.reuse is None and len(self.direct) != self.size:
            return None
        return self.direct | (self.reuse or set())


class Snapshot:
    def __init__(self):
        self.runs = {}
        self.observations = {}
        self.clocks = defaultdict(dict)

    def append(self, kind, *data):
        if kind == "run":
            record = Scan(*data)
            require(record.uuid not in self.runs and record.size == record.counts["total"], "invalid manifest")
            self.runs[record.uuid] = record
        elif kind == "clock":
            source, external, *values = data
            require(external not in self.clocks[source], "duplicate clock")
            self.clocks[source][external] = values
        else:
            run = self.runs[data[0]]
            if kind == "direct":
                _, source, stamp, obs, external, signature = data
                require(obs not in self.observations and (source, stamp) == (run.source, run.stamp), "wrong origin")
                self.observations[obs] = external, signature
                run.direct.add(obs)
            elif kind == "event":
                _, obs, event = data
                require(obs not in run.events[event], "duplicate event")
                run.events[event].add(obs)
            elif kind == "reuse":
                _, ids = data
                require(run.reuse is None and len(set(ids)) == len(ids), "duplicate reused member")
                run.reuse = set(ids)
            else:
                raise ValueError("unexpected row")

    def series(self, source):
        return sorted((r for r in self.runs.values() if r.source == source),
                      key=lambda r: datetime.fromisoformat(r.stamp))


def prefix(main, earlier):
    """Integer observation IDs alone are not portable across divergent databases."""
    overlap = main.runs.keys() & earlier.runs.keys()
    shared = main.observations.keys() & earlier.observations.keys()
    matching = sum(main.observations[k] == earlier.observations[k] for k in shared)
    result = dict(runs=len(earlier.runs), same_run_ids=len(overlap), observations=len(earlier.observations),
                  same_integer_ids=len(shared), identical_rows=matching, compatible=False)
    if not overlap:
        return result
    for source in main.clocks:
        old = earlier.series(source)
        require(old and [r.uuid for r in old] == [r.uuid for r in main.series(source)[:len(old)]],
                "not a complete prefix")
    require(overlap == earlier.runs.keys() and matching == len(earlier.observations), "divergent observations")
    for run in earlier.runs.values():
        reference = main.runs[run.uuid]
        require((reference.signature, reference.direct, reference.events) ==
                (run.signature, run.direct, run.events), "divergent source scan")
    result["compatible"] = True
    return result


def active_sets(runs, observations):
    """Reconstruct the risk set before each run's misses, never its membership."""
    active, ever = {}, set()
    for r in runs:
        additions, returns, removed = (r.events.get(name, set()) for name in ("new", "relisted", "withdrawn"))
        require((additions | returns) <= r.direct and not additions & returns, "missing entry event")
        require(all(len(r.events.get(name, ())) == r.counts[name] for name in ("new", "relisted", "withdrawn")),
                "unexpected event count")
        direct_ids = set()
        for obs in r.direct:
            external = observations[obs][0]
            require(external not in direct_ids and (obs in additions) == (external not in ever)
                    and (obs in returns) == (external in ever and external not in active), "unexpected entry")
            direct_ids.add(external)
            ever.add(external)
            active[external] = obs
        possible = frozenset(active.values())
        require(len(possible) == r.size + r.counts["missing"], "manifest and active count disagree")
        require(removed <= possible and not removed & r.direct, "impossible withdrawal")
        if (labels := r.labels()) is not None:
            require(len(labels) == r.size and labels <= possible - removed and not (r.reuse or set()) & r.direct,
                    "invalid retained membership")
        for obs in removed:
            del active[observations[obs][0]]
        yield possible


def clock_evidence(runs, snapshots, observations, possible):
    """Positive evidence is last_seen, not last_complete_run (misses advance that clock)."""
    source = runs[0].source
    by_stamp = {r.stamp: i for i, r in enumerate(runs)}
    by_uuid = {r.uuid: i for i, r in enumerate(runs)}
    require(len(by_stamp) == len(runs), "ambiguous source clock")
    positives = [set() for _ in runs]
    negatives = [set() for _ in runs]
    ends = {}
    for snap in snapshots:
        checkpoint = len(snap.series(source)) - 1
        rows = snap.clocks[source]
        current = {observations[obs][0]: obs for r in runs[:checkpoint + 1] for obs in r.direct}
        require(current == {k: v[0] for k, v in rows.items()}, "incomplete or superseded offer clocks")
        final = set()
        for external, (obs, last, state, seen, since, misses) in rows.items():
            first, end = by_stamp[seen], by_uuid[last]
            require(first <= end <= checkpoint and observations[obs][0] == external
                    and obs in possible[first] and obs in possible[end], "unbound offer clock")
            require(misses == end - first and since == (runs[first+1].stamp if misses else None),
                    "invalid missing interval")
            if state == "active":
                require(end == checkpoint and obs not in runs[end].events.get("withdrawn", ()), "bad active end")
            else:
                require(state == "withdrawn" and misses and obs in runs[end].events.get("withdrawn", ()),
                        "bad withdrawal clock")
            positives[first].add(obs)
            for i in range(first + 1, end + 1):
                negatives[i].add(obs)
            if first == checkpoint:
                final.add(obs)
        r = runs[checkpoint]
        require(len(final) == r.size and r.direct <= final and len(negatives[checkpoint]) == r.counts["missing"],
                "incomplete checkpoint")
        ends[checkpoint] = final
    return positives, negatives, ends


def withdrawal_starts(times, i):
    """Feasible starts under the historical >=3 misses AND >=24 hours rule.

    The preceding scan must not already have crossed both thresholds.
    Ambiguous starts stay ambiguous even when scan times are only seconds apart.
    """
    day = timedelta(days=1)
    first = min(i - 2, bisect_right(times, times[i-1] - day))
    last = min(i - 2, bisect_right(times, times[i] - day) - 1)
    return range(max(1, first), last + 1)


def constrain(runs, possible, yes, no):
    times = [datetime.fromisoformat(r.stamp) for r in runs]
    for i, r in enumerate(runs):
        for obs in r.events.get("withdrawn", ()):
            starts = [s for s in withdrawal_starts(times, i)
                      if obs in possible[s-1] and obs not in no[s-1]
                      and all(obs not in yes[t] for t in range(s, i+1))]
            require(starts, "withdrawal policy and clocks disagree")
            for t in range(max(starts), i+1):
                no[t].add(obs)
            if len(starts) == 1:
                yes[starts[0]-1].add(obs)


def attributes(path):
    groups = defaultdict(set)
    with path.open() as handle:
        for line in handle:
            source, _, obs, kind, area, price, level, vat, road, _ = json.loads(line)
            groups["commercial"].add(obs)
            if kind == "Shop":
                groups["shops"].add(obs)
            if level is not None:
                groups["floor"].add(obs)
            if vat in BINARY:
                groups["vat"].add(obs)
            if road:
                groups["street"].add(obs)
            if (source == "imot" and kind == "Shop" and area and price and Decimal(price) <= 2000
                    and 50 <= Decimal(area) <= 150):
                groups["pilot"].add(obs)
    return groups


def limits(n, forced, possible, group):
    """Tight count bounds for this scan alone, given the mandatory IDs and total n."""
    low = len(forced & group)
    high = len(possible & group)
    return [max(low, n - (len(possible) - high)), min(high, low + n - len(forced))]


def audit(source, snapshots, groups, recovered):
    main = snapshots[-1]
    runs = main.series(source)
    require(runs and len({(r.parser, r.scope) for r in runs}) == 1, "changed parser or collection scope")
    risks = list(active_sets(runs, main.observations))
    pos, neg, checkpoints = clock_evidence(runs, snapshots, main.observations, risks)
    certain = [r.direct | pos[i] for i, r in enumerate(runs)]
    absent = [r.events.get("withdrawn", set()) | neg[i] for i, r in enumerate(runs)]
    timed_in, timed_out = list(map(set, certain)), list(map(set, absent))
    constrain(runs, risks, timed_in, timed_out)
    scores = defaultdict(Counter)
    unresolved = defaultdict(Counter)
    history = []
    for i, (r, possible) in enumerate(zip(runs, risks, strict=True)):
        truth = r.labels()
        raw = possible - r.events.get("withdrawn", set())
        bounds = {}
        evidence = None
        for stage, required, allowed in (
                ("direct", r.direct, raw),
                ("checkpoint", checkpoints.get(i, r.direct), checkpoints.get(i, raw)),
                ("clocks", certain[i], possible - absent[i]),
                ("policy", timed_in[i], possible - timed_out[i])):
            require(required <= allowed <= possible and len(required) <= r.size <= len(allowed),
                    "impossible membership interval")
            # If every absence is accounted for, there is no degree of freedom.
            if len(allowed) == r.size:
                required = allowed
            if len(required) == r.size:
                allowed = required
            complete = len(required) == r.size
            intervals = {name: limits(r.size, required, allowed, group) for name, group in groups.items()}
            if truth is not None:
                require(stage == "policy" or required <= truth <= allowed,
                        "snapshot evidence contradicts an existing manifest")
                if r.reuse is None:
                    continue
                tally = scores[stage]
                tally["scans"] += 1
                tally["expected"] += len(truth)
                tally["complete"] += complete
                tally["confirmed"] += len(required & truth)
                tally["false_inclusions"] += len(required - truth)
                tally["false_exclusions"] += len(truth - allowed)
                tally["extras_if_all_used"] += len(allowed - truth)
                tally["correct_exclusions"] += len(possible - allowed - truth)
                tally["commercial_confirmed"] += len(required & truth & groups["commercial"])
                tally["commercial_expected"] += len(truth & groups["commercial"])
                tally["commercial_extras_if_all_used"] += len((allowed - truth) & groups["commercial"])
                tally["commercial_false_inclusions"] += len((required - truth) & groups["commercial"])
                tally["commercial_false_exclusions"] += len((truth - allowed) & groups["commercial"])
                tally["interval_misses"] += sum(not (intervals[g][0] <= len(truth & ids) <= intervals[g][1])
                                               for g, ids in groups.items())
                tally["intervals"] += len(groups)
                if i not in checkpoints:
                    tally["interior_complete"] += complete
                    tally["interior_scans"] += 1
            else:
                tally = unresolved[stage]
                tally["scans"] += 1
                tally["complete"] += complete
                tally["confirmed"] += len(required)
                tally["expected"] += r.size
                tally["unknown_misses"] += len(allowed) - r.size
                tally["unknown_ids"] += len(allowed) - len(required)
                tally["commercial_confirmed"] += len(required & groups["commercial"])
                tally["commercial_range_width_sum"] += intervals["commercial"][1] - intervals["commercial"][0]
                tally["widest_commercial_range"] = max(tally["widest_commercial_range"],
                                                        intervals["commercial"][1] - intervals["commercial"][0])
                if stage != "checkpoint":
                    bounds[stage] = intervals
                if complete and not evidence:
                    evidence = stage
                    if stage in ("checkpoint", "clocks"):
                        # A rule-dependent singleton is deliberately excluded.
                        recovered.append(dict(source=source, observed=r.stamp, proof=stage,
                                              members=sorted(required)))
        if truth is None:
            history.append(dict(observed=r.stamp, direct=len(r.direct), manifest=r.size,
                                complete_by=evidence, bounds=bounds))
    for tally in scores.values():
        tally["coverage"] = ratio(tally["confirmed"] + tally["false_inclusions"], tally["expected"])
        tally["precision"] = ratio(tally["confirmed"], tally["confirmed"] + tally["false_inclusions"])
        tally["commercial_coverage"] = ratio(tally["commercial_confirmed"] + tally["commercial_false_inclusions"],
                                             tally["commercial_expected"])
    return dict(scans=len(runs), masked_scans=scores, incomplete_scans=unresolved, history=history)


def compare(backups, groups, recovered):
    main = backups["quality"]
    earlier = {name: prefix(main, snap) for name, snap in backups.items() if name != "quality"}
    snapshots = [backups[name] for name, item in earlier.items() if item["compatible"]] + [main]
    return {"prefixes": earlier, "sources": {
        s: audit(s, snapshots, groups, recovered) for s in sorted(main.clocks)}}


def stream(lines):
    current = None
    backups = {}
    for line in lines:
        if not line.strip():
            continue
        row = json.loads(line)
        if row[0] == "backup":
            require(row[1] not in backups, "duplicate backup")
            current = backups[row[1]] = Snapshot()
        else:
            require(current is not None, "missing backup marker")
            current.append(*row)
    return backups


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("run", type=Path)
    cli.add_argument("--archive", type=Path)
    args = cli.parse_args()
    os.umask(0o077)
    require(not args.run.is_symlink() and args.run.is_dir() and not args.run.stat().st_mode & 0o077
            and not args.run.resolve().is_relative_to(Path(__file__).resolve().parents[1]),
            "use a private directory outside the repository")
    recovered = []
    result = compare(stream(sys.stdin), attributes(args.run / "timeline.jsonl"), recovered)
    rows = read(args.run / "quality.v2.jsonl")
    extra = {}
    if args.archive and (args.run / "checks/new-sales.jsonl").is_file():
        from combined import checked
        extra = checked(rows, args.run / "checks", args.archive)
    selected = {(r["source"], r["observed"]): set(r["members"]) for r in recovered}
    result["reconstructed_scans"] = timeline(args.run / "timeline.jsonl", set(selected), rows, extra,
                                             recovered=selected)
    with (args.run / "recovered-members.jsonl").open("x", encoding="utf-8") as file:
        for record in recovered:
            print(json.dumps(record, sort_keys=True), file=file)
    print(render(result), end="")
