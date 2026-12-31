"""Measure field continuity within each collector history. Never fill a row."""
import argparse
from collections import Counter, defaultdict
from datetime import datetime, timedelta
import json
from pathlib import Path
from typing import NamedTuple

from cohorts import key, read, shop
from links import stable
from metrics import BINARY, render, score


class Event(NamedTuple):
    observation: int
    at: datetime
    floor: int | None
    vat: str | None
    source: str
    terms: int
    position: int | None
    except_floor: int | None


def sql(rows):
    ids = [r["obs_id"] for r in rows]
    if not ids or len(ids) != len(set(ids)) or any(type(i) is not int or i <= 0 for i in ids):
        raise ValueError("unusable observation key")
    return Path(__file__).with_suffix(".sql").read_text().replace(":ids", ",".join(map(str, ids)))


def histories(rows, lines):
    selected = {r["obs_id"]: r for r in rows}
    ledger, seen = defaultdict(list), set()
    for line in lines:
        target, obs, portal, serial, at, level, vat, geo, terms, pos, rest = json.loads(line)
        if target not in selected or key(selected[target]) != (portal, serial) or obs in seen:
            raise ValueError("misbound or repeated observation")
        seen.add(obs)
        at = datetime.fromisoformat(at)
        if at.tzinfo is None or (ledger[target] and ledger[target][-1].at >= at):
            raise ValueError("invalid or non-increasing history")
        if ((level is not None and type(level) is not int) or vat not in BINARY | {None, "unknown"}
                or type(terms) is not int or terms < 1 or (pos is not None and (type(pos) is not int or pos < 1))
                or (portal == "address" and (type(rest) is not int or rest < 1))):
            raise ValueError("unexpected historical field")
        ledger[target].append(Event(obs, at, level, vat if vat in BINARY else None, geo, terms, pos, rest))
    if ledger.keys() != selected.keys() or len(selected) != len(rows):
        raise ValueError("incomplete set of active offers")
    for row in rows:
        last = ledger[row["obs_id"]][-1]
        if (last.observation != row["obs_id"] or last.at != datetime.fromisoformat(row["observed_at"])
                or last.floor != row["floor"] or last.vat != (row["vat"] if row["vat"] in BINARY else None)
                or last.source != row["geo_source"] or (last.position is not None) != row["pin"]):
            raise ValueError("latest observation mismatch")
    return ledger


def prior(events, field, row):
    """Mask the last reading. A missing prior is an abstention."""
    result = {"prior_known": None, "stable": None, "at_observation": None, "recent": None, "repeated": None}
    earlier = [e for e in events[:-1] if getattr(e, field) is not None]
    if not earlier:
        return result
    candidate = getattr(earlier[-1], field)
    result["prior_known"] = candidate
    if row["missing"] or len({e.terms for e in events}) != 1 or len({getattr(e, field) for e in earlier}) != 1:
        return result
    result["stable"] = candidate
    if events[-1].at - earlier[-1].at <= timedelta(days=7):
        result["at_observation"] = candidate
    # The last date the offer was seen can postdate the most recent direct
    # observation. Do not treat reuse of a row as a new independent reading.
    cutoff = datetime.fromisoformat(row["last_seen"]) - timedelta(days=7)
    days = {e.at.date() for e in earlier if e.at >= cutoff}
    if days:
        result["recent"] = candidate
    if len(days) >= 2:
        result["repeated"] = candidate
    return result


def trials(rows, ledger):
    summary = {"offers": len(rows), "observations": sum(len(ledger[r["obs_id"]]) for r in rows)}
    for field in ("floor", "vat", "position"):
        forecasts = defaultdict(list)
        counts = Counter()
        for row in rows:
            events = ledger[row["obs_id"]]
            readings = [getattr(e, field) for e in events]
            distinct = set(readings) - {None}
            counts["multiple_values"] += len(distinct) > 1
            counts["both_blank_and_known"] += bool(distinct and None in readings)
            counts["known_then_blank"] += bool(distinct and readings[-1] is None)
            for name, value in prior(events, field, row).items():
                forecasts[name].append((value, readings[-1]))
        summary[field] = {**counts, "masked_latest": {k: score(data) for k, data in forecasts.items()}}
    return summary


def address_history(rows, ledger):
    """Adjacent complete Address panels for this snapshot's fixed active IDs."""
    by_time = defaultdict(dict)
    for row in rows:
        if row["source"] == "address":
            for event in ledger[row["obs_id"]]:
                by_time[event.at][key(row)] = event
    counts, changes = Counter(), []
    previous, stamp = {}, None
    for at, current in sorted(by_time.items()):
        counts["with_pin_and_floor" if any(e.position and e.floor is not None for e in current.values())
               else "without_joint_fields"] += 1
        if stamp:
            shared = previous.keys() & current.keys()
            matched = [(previous[k], current[k]) for k in shared if previous[k].terms == current[k].terms]
            labelled = [(a.floor, b.floor) for a, b in matched]
            if any(a != b for a, b in labelled):
                gained = {k: current[k] for k in shared if previous[k].terms == current[k].terms
                          and previous[k].floor is None and current[k].floor is not None}
                before, after = [p for t, p in by_time.items() if t < at], [p for t, p in by_time.items() if t >= at]
                changes.append({"earlier": stamp.isoformat(), "later": at.isoformat(),
                                "same_ids": len(shared), "same_terms": len(matched),
                                "same_except_floor": sum(a.except_floor == b.except_floor for a, b in matched),
                                "added_ground": sum(e.floor == 0 for e in gained.values()),
                                "added_all_earlier_blank": sum(all(k in p and p[k].floor is None for p in before)
                                                               for k in gained),
                                "added_all_later_equal": sum(all(k in p and p[k].floor == e.floor for p in after)
                                                             for k, e in gained.items()),
                                "unchanged_pins": sum(a.position == b.position and a.position is not None
                                                      for a, b in matched),
                                "before_floors": sum(a is not None for a, _ in labelled),
                                "after_floors": sum(b is not None for _, b in labelled),
                                "added_on_pinned": sum(a.floor is None and b.floor is not None
                                                       and a.position == b.position and b.position is not None
                                                       for a, b in matched),
                                "lost": sum(a is not None and b is None for a, b in labelled),
                                "changed": sum(a is not None and b is not None and a != b for a, b in labelled)})
        previous, stamp = current, at
    return {"direct_times": len(by_time), **counts, "changes": changes}


def overlaps(latest, earlier):
    lookup = {key(r): r for r in earlier}
    counts = Counter()
    for row in latest:
        if row["source"] != "address":
            continue
        old = lookup.get(key(row))
        if not stable(old, row):
            continue
        counts["stable"] += 1
        if old["floor"] is not None and row["floor"] is None:
            counts["lost"] += 1
            counts["pilot"] += shop(row)
            counts["ground"] += old["floor"] == 0
            counts["pilot_ground"] += shop(row) and old["floor"] == 0
            counts["same_pin"] += bool(old["pin"] and row["pin"] and
                                       (old["lat"], old["lng"]) == (row["lat"], row["lng"]))
            counts["new_pin"] += row["pin"] and not old["pin"]
    return dict(counts)


def run(directory):
    report = {}
    latest = read(directory / "quality.v2.jsonl")
    for db in ("quality", "early", "prior"):
        source = directory / f"{db}.v2.jsonl"
        if not source.exists():
            continue
        rows = read(source)
        with (directory / f"{db}.continuity.jsonl").open() as stream:
            ledger = histories(rows, stream)
        report[db] = {"all": trials(rows, ledger), "pilot": trials([r for r in rows if shop(r)], ledger),
                      "address": address_history(rows, ledger)}
        if db != "quality":
            report[db]["address_vs_latest"] = overlaps(latest, rows)
    return report


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("path", type=Path)
    cli.add_argument("--sql", action="store_true", help="generate a read-only query from one grouped inventory")
    args = cli.parse_args()
    print(sql(read(args.path)) if args.sql else render(run(args.path)), end="")
