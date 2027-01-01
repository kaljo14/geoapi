"""Try to link saved media references. No requests, images, output keys or transfers."""
import argparse
from collections import Counter, defaultdict
from decimal import Decimal
from itertools import combinations
import json
from pathlib import Path
import re
import sys

from cohorts import key, observation_sql, read
from links import district, eligible
from metrics import ratio, render

RULES = ("literal", "path", "filename", "stem", "digits")
BACKUPS = ("quality", "early", "prior")


def inventory(rows):
    by_obs = {r["obs_id"]: r for r in rows}
    if not by_obs or len(by_obs) != len(rows) or len(set(map(key, rows))) != len(rows):
        raise ValueError("ambiguous inventory")
    return by_obs


def tokens(rows, lines):
    # The left join supplies a single explicit all-null record for an offer
    # without media. Absence of that record means the extraction was incomplete.
    found, empty = set(), set()
    results = {label: {name: defaultdict(set) for name in RULES} for label in ("all", "without_id_in_path")}
    for obs, source, serial, embedded, values in lines:
        if (type(obs) is not int or obs not in rows or (source, serial) != key(rows[obs]) or obs in empty
                or not isinstance(values, list) or len(values) != len(RULES)):
            raise ValueError("wrong snapshot or reference binding")
        if values[0] is None:
            if embedded is not None or any(x is not None for x in values) or obs in found:
                raise ValueError("unexpected record for missing media")
            empty.add(obs)
        elif type(embedded) is not bool:
            raise ValueError("missing path test")
        for rule, token in zip(RULES, values):
            if token is not None:
                matches = results["all"][rule][token]
                if not re.fullmatch("[0-9a-f]{64}", token) or (rule == "literal" and obs in matches):
                    raise ValueError("invalid or repeated reference")
                matches.add(obs)
                if not embedded:
                    results["without_id_in_path"][rule][token].add(obs)
        found.add(obs)
    if found != rows.keys():
        raise ValueError("incomplete media input")
    return results


def equal_amount(a, b, field):
    return bool(a[field] and b[field] and Decimal(a[field]) == Decimal(b[field]) > 0)


def collisions(groups, source):
    """Count collisions once per key and once per unordered pair, not per photo."""
    pairs = Counter()
    shared = cross_keys = 0
    for ids in groups.values():
        if len(ids) < 2:
            continue
        shared += 1
        portals = defaultdict(list)
        for obs in ids:
            portals[source(obs).removesuffix("_sale")].append(obs)
        if len(portals) > 1:
            cross_keys += 1
            for one, two in combinations(portals.values(), 2):
                pairs.update((min(a, b), max(a, b)) for a in one for b in two)
    return shared, cross_keys, pairs


def close_terms(a, b):
    if not all(r[k] and Decimal(r[k]) > 0 for k in ("area", "price") for r in (a, b)):
        return False
    amounts = [(Decimal(a[k]), Decimal(b[k])) for k in ("area", "price")]
    return all(20 * abs(x-y) <= max(x, y) for x, y in amounts)


def across_dates(data, rule):
    # No identity transfer between dates. Count each unordered pair once,
    # allowing even different dates and unconfirmed terms in this upper bound.
    by_id, groups = defaultdict(list), defaultdict(set)
    for rows, indexes in data.values():
        for r in rows.values():
            by_id[key(r)].append(r)
        for token, ids in indexes["all"][rule].items():
            groups[token].update(key(rows[i]) for i in ids)
    _, cross_keys, pairs = collisions(groups, lambda item: item[0])
    return dict(cross_portal_keys=cross_keys, cross_portal_pairs=len(pairs),
                within_5pct_any_dates=sum(any(close_terms(a, b) for a in by_id[i] for b in by_id[j])
                                          for i, j in pairs))


def cross(rows, groups):
    shared, cross_keys, pairs = collisions(groups, lambda i: rows[i]["source"])
    touched = {i for ids in groups.values() for i in ids}
    results = dict(offers=len(rows), with_key=len(touched), offer_key_memberships=sum(map(len, groups.values())),
                   unique_keys=len(groups), shared_keys=shared,
                   cross_portal_keys=cross_keys, cross_portal_pairs=len(pairs),
                   max_shared_keys=max(pairs.values(), default=0), same_market=0, same_kind=0,
                   same_district=0, same_area=0, same_price=0, comparable_within_5pct=0,
                   distinct_participants=len({v for pair in pairs for v in pair}))
    for left, right in pairs:
        a, b = rows[left], rows[right]
        market = a["market"] == b["market"]
        kind = bool(a["kind"] and a["kind"] == b["kind"])
        place = bool(district(a) and district(a) == district(b))
        results["same_market"] += market
        results["same_kind"] += kind
        results["same_district"] += place
        results["same_area"] += equal_amount(a, b, "area")
        results["same_price"] += (equal_amount(a, b, "price") and a["currency"] is not None
                                  and a["currency"] == b["currency"] and a["period"] is not None
                                  and a["period"] == b["period"])
        if market and kind and place and eligible(a) and eligible(b):
            results["comparable_within_5pct"] += close_terms(a, b)
    return results


def compare(before, after, earlier, current, *, exclude):
    """Use only the source and an intersecting key, then require reciprocal uniqueness."""
    forward, reverse = defaultdict(set), defaultdict(set)
    for token in earlier.keys() & current.keys():
        for i in earlier[token]:
            for j in current[token]:
                if before[i]["source"] != after[j]["source"]:
                    continue
                if exclude and key(before[i]) == key(after[j]):
                    continue
                forward[i].add(j)
                reverse[j].add(i)
    choices = {}
    for i, ids in forward.items():
        if len(ids) == 1:
            j = next(iter(ids))
            if len(reverse[j]) == 1:
                choices[i] = j
    truth = set() if exclude else set(map(key, after.values()))
    exact = [(i, j) for i, j in choices.items() if key(before[i]) == key(after[j])]
    tp = len(exact)
    different_times = sum(before[i]["observed_at"] != after[j]["observed_at"] for i, j in exact)
    positives = sum(key(r) in truth for r in before.values())
    fp = len(choices) - tp
    absent = len(before) - positives
    wrong_absent = sum(key(before[i]) not in truth for i in choices)
    return dict(queries=len(before), same_id_present=positives, any_candidate=len(forward),
                proposals=len(choices), exact=tp, different_observation_times=different_times,
                wrong=fp, wrong_when_absent=wrong_absent,
                missed=positives-tp, coverage=ratio(len(choices), len(before)),
                precision=ratio(tp, len(choices)), recall=ratio(tp, positives),
                absent_false_positive_rate=ratio(wrong_absent, absent),
                decision_accuracy=ratio(tp+absent-wrong_absent, len(before)))


def records(lines):
    for line in lines:
        value = json.loads(line)
        if value == ["end"]:
            return
        yield value
    raise ValueError("truncated media stream")


def run(root, lines):
    data = {}
    names = [name for name in BACKUPS if (root / f"{name}.v2.jsonl").is_file()]
    # Each query is delimited. We never write its rows or the inverted indexes.
    for name in names:
        if json.loads(next(lines, "null")) != ["backup", name]:
            raise ValueError("missing media snapshot")
        rows = inventory(read(root / f"{name}.v2.jsonl"))
        group = tokens(rows, records(lines))
        data[name] = rows, group
    if next(lines, None) is not None or "quality" not in data:
        raise ValueError("invalid media stream")
    current, latest = data["quality"]
    report = {"cross_portal_unit_accuracy": None, "transfers": 0}
    if len(data) > 1:
        report["across_dates"] = {rule: across_dates(data, rule) for rule in RULES}
    for mode in latest:
        results = report[mode] = {"comparisons": {}}
        for name, (rows, groups) in data.items():
            results[name] = {k: cross(rows, groups[mode][k]) for k in RULES}
            if name != "quality":
                results["comparisons"][name] = {
                    k: {label: compare(rows, current, groups[mode][k], latest[mode][k], exclude=remove)
                        for label, remove in (("normal", False), ("true_edges_removed", True))}
                    for k in RULES}
    return report


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("path", type=Path)
    cli.add_argument("--sql", action="store_true", help="read active references for one grouped inventory")
    args = cli.parse_args()
    if args.sql:
        print(observation_sql(read(args.path), Path(__file__).with_suffix(".sql")), end="")
    else:
        print(render(run(args.path, sys.stdin)), end="")
