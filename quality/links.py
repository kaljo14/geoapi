"""Generate private cross-portal review leads, never links, transfers or pins."""
import argparse
from collections import Counter, defaultdict
from decimal import Decimal
from functools import lru_cache
from itertools import combinations
import json
from math import asin, cos, radians, sin, sqrt
from pathlib import Path
import re

from cohorts import key, read, shop
from metrics import VAT, render

CORE = ("url", "market", "raw_kind", "district", "area", "max_area", "price",
        "currency", "transaction", "period", "price_from")


@lru_cache(maxsize=1)
def aliases():
    # Keep subdivisions. The other Go aliases for villages are deliberately
    # not inferred from prefixes here. Fail if the city allowlist changes shape.
    go = (Path(__file__).parents[1] / "internal/handler/comparable_districts.go").read_text()
    groups = go.split("groups := [][]string{", 1)[1].split("names := ", 1)[0]
    names = {}
    for row in re.findall(r'^\s*\{("[^{}\n]+")\},$', groups, re.M):
        group = json.loads("[" + row + "]")
        for label in group:
            canonical = names.setdefault(label.lower(), group[0].lower())
            if canonical != group[0].lower():
                raise ValueError("ambiguous city alias")
    if names.get("center") != "център" or len(names) < 100:
        raise ValueError("unsupported district map")
    return names


def district(row):
    raw = (row["district"] or "").strip().lower()
    return aliases().get(raw, raw)


def eligible(r):
    return (not r["missing"] and not r["grouped"] and r["market"] == r["transaction"]
            and r["period"] == ("month" if r["market"] == "rent" else "total")
            and r["currency"] == "EUR" and not r["price_from"] and not r["max_area"]
            and district(r) not in ("", "sofia", "sofiya", "софия", "град софия", "гр. софия")
            and bool(r["price"]) and bool(r["area"])
            and Decimal(r["price"]) > 0 and Decimal(r["area"]) > 0)


def stable(a, b):
    return bool(a and b and key(a) == key(b) and not a["missing"] and not b["missing"]
                and all(a[k] == b[k] for k in CORE))


def temporal(previous, latest):
    previous = {key(x): x for x in previous}
    totals = defaultdict(Counter)
    for r in latest:
        earlier = previous.get(key(r))
        if not earlier:
            continue
        for scope in ("all", "pilot" if shop(r) and shop(earlier) else "outside_paired_pilot"):
            counts = totals[scope]
            counts["same_id"] += 1
            if not stable(earlier, r):
                counts["changed_or_missed"] += 1
                continue
            counts["stable"] += 1
            for field in ("floor", "vat"):
                a, b = [v[field] if field == "floor" or v[field] in VAT else None for v in (earlier, r)]
                if a is not None and b is not None:
                    counts[field + ("_consistent" if a == b else "_contradiction")] += 1
                elif a is not None:
                    counts[field + "_previous_only"] += 1
                    counts[field + "_previous_only_" + r["source"]] += 1
                elif b is not None:
                    counts[field + "_latest_only"] += 1
            if earlier["pin"] and not r["pin"]:
                counts["previous_pin_only"] += 1
    return totals


def distance(a, b):
    if not (a["pin"] and b["pin"]):
        return None
    y1, y2, dx = radians(a["lat"]), radians(b["lat"]), radians(a["lng"] - b["lng"])
    h = sin((y1-y2)/2)**2 + cos(y1)*cos(y2)*sin(dx/2)**2
    return 12742017.6 * asin(sqrt(h))


def assess(a, b, supplements):
    values = {}
    conflict = set()
    for field in ("floor", "vat"):
        both = []
        for r in (a, b):
            saved = r[field] if field == "floor" or r[field] in VAT else None
            note = supplements.get(key(r), {}).get(field, {})
            extra = note.get("value") if note.get("status") == "structured" else None
            if note.get("status") == "conflict" or (extra is not None and saved not in (None, extra)):
                conflict.add(field + "_inside_ad")
                extra = None
            both.append(extra if saved is None else saved)
        if None not in both and both[0] != both[1]:
            conflict.add(field)
        values[field] = both
    metres = distance(a, b)
    if metres is not None and metres > 100:
        conflict.add("far_pins")
    if a["clue"] and b["clue"] and a["clue"] != b["clue"]:
        conflict.add("street")
    return {
        "conflicts": sorted(conflict),
        "vat_state_equal": values["vat"][0] == values["vat"][1],
        "known_vat_equal": None not in values["vat"] and "vat" not in conflict,
        "known_floor_equal": None not in values["floor"] and "floor" not in conflict,
        "nearby_pins": metres is not None and metres <= 100,
    }


def pairs(rows, *, supplements=None, histories=(), comparisons=None):
    """Agreement is symmetric and missingness is never supporting evidence."""
    supplements = supplements or {}
    dates = [{key(r): r for r in history} for history in histories]
    buckets = defaultdict(lambda: defaultdict(list))
    counts = defaultdict(Counter)
    leads = []
    sizes = Counter()
    for r in rows:
        if eligible(r):
            scope = r["market"], r["kind"], district(r)
            size = Decimal(r["area"]), Decimal(r["price"])
            sizes[scope, size] += 1
            buckets[scope][r["source"]].append((size, r))
    for scope, sources in buckets.items():
        market, kind, _ = scope
        for one, two in combinations(sorted(sources), 2):
            for left, a in sources[one]:
                for right, b in sources[two]:
                    if any(20 * abs(x-y) > max(x, y) for x, y in zip(left, right)):
                        continue
                    e = assess(a, b, supplements)
                    exact = left == right
                    isolated = exact and sizes[scope, left] == 2
                    consistent = isolated and not e["conflicts"]
                    state_equal = consistent and e["vat_state_equal"]
                    previous_hint = (isolated and a["vat"] == b["vat"] and not assess(a, b, {})["conflicts"])
                    supported = consistent and (e["known_floor_equal"] or e["known_vat_equal"] or e["nearby_pins"])
                    if comparisons is not None:
                        # The verification frame must include rejected candidates.
                        comparisons.append(((a, b), dict(exact=exact, isolated=isolated,
                                                         consistent=consistent, supported=supported)))
                    repeated = sum(all(stable(before.get(key(r)), r) for r in (a, b)) for before in dates)
                    scopes = [market, market + "_" + kind]
                    if shop(a) or shop(b):
                        scopes.append("pilot")
                    for group in scopes:
                        rates = counts[group]
                        rates["within_5pct"] += 1
                        rates["near_conflicts"] += bool(e["conflicts"])
                        if exact:
                            rates["exact"] += 1
                            rates["exact_conflicts"] += bool(e["conflicts"])
                            rates["exact_floor_equal"] += e["known_floor_equal"]
                            rates["exact_vat_equal"] += e["known_vat_equal"]
                            rates["isolated"] += isolated
                            rates["no_conflicts"] += consistent
                            rates["equal_vat_state"] += state_equal
                            rates["veto_only"] += previous_hint and state_equal
                            rates["veto_conflict"] += previous_hint and bool(e["conflicts"])
                            rates["veto_vat_asymmetry"] += previous_hint and consistent and not state_equal
                            rates["additional_evidence"] += supported
                            rates["both_fields_agree"] += supported and e["known_floor_equal"] and e["known_vat_equal"]
                            rates["consistent_seen_before"] += bool(consistent and repeated)
                            rates["supported_seen_before"] += bool(supported and repeated)
                    if consistent:
                        leads.append({
                            "action": "manual_review", "rule": "same-commercial-terms-v1",
                            "market": market, "kind": kind, "extra_agreement": supported,
                            "same_vat_before_and_after": previous_hint and state_equal,
                            "previous_same_terms": repeated, **e,
                            "observations": [{"source": r["source"], "id": r["id"], "observation_id": r["obs_id"],
                                              "last_seen": r["last_seen"],
                                              "detail_check": supplements.get(key(r), {}).get("checked_at")}
                                             for r in (a, b)],
                        })
    return counts, leads


def older_floor_check(previous, comparisons, selected):
    """Diagnostic agreement only. Do not write to the candidate set or its evidence."""
    earlier = {key(r): r for r in previous}
    totals = defaultdict(Counter)
    contributors = defaultdict(lambda: defaultdict(Counter))
    for pair, decision in comparisons:
        groups = ["near", "exact" if decision["exact"] else "not_exact"]
        groups.extend(flag for flag in ("isolated", "consistent", "supported") if decision[flag])
        for group in groups:
            totals[group]["pairs"] += 1
        if not all(stable(earlier.get(key(r)), r) for r in pair):
            continue
        current, historical = [], []
        added = []
        disputed = False
        for row in pair:
            k = key(row)
            note = selected.get(k, {})
            if note and (note.get("obs_id") != row["obs_id"] or key(note) != k):
                raise ValueError("unmatched pair observation")
            saved = row["floor"]
            detail = note.get("floor", {})
            value = detail.get("value") if detail.get("status") == "structured" else None
            disputed |= detail.get("status") == "conflict" or (value is not None and saved not in (None, value))
            label = saved if saved is not None else value
            current.append(label)
            prior = earlier[k]["floor"]
            if label is None and prior is not None:
                added.append(k)
            historical.append(prior if label is None else label)
        if disputed:
            outcome = "current_conflict"
        elif None not in current:
            outcome = "current_agree" if current[0] == current[1] else "current_differ"
        elif None in historical:
            outcome = "still_unknown"
        else:
            outcome = "extra_agree" if historical[0] == historical[1] else "extra_differ"
        for group in groups:
            totals[group]["same_terms_on_both"] += 1
            totals[group][outcome] += 1
            if outcome in ("extra_agree", "extra_differ"):
                for k in added:
                    contributors[group][k][outcome] += 1
    for group, counts in totals.items():
        counts["earlier_ads_used"] = len(contributors[group])
        counts["earlier_ads_with_both_outcomes"] = sum(len(v) == 2 for v in contributors[group].values())
        # A repeated advertisement can dominate the disagreement count.
        used = list(contributors[group].values())
        counts["most_comparisons_per_earlier_ad"] = max((sum(v.values()) for v in used), default=0)
        counts["most_disagreements_per_earlier_ad"] = max((v["extra_differ"] for v in used), default=0)
    return totals


def benchmark(history, latest, extra):
    selected = {k: v for k, v in extra.items() if v["result"] == "matched"}
    comparisons = []
    with_checks, _ = pairs(latest, supplements=selected, histories=history, comparisons=comparisons)
    return {
        "older": [pairs(entries)[0] for entries in history],
        "continuity": [temporal(entries, latest) for entries in history],
        "latest": pairs(latest, histories=history)[0],
        "with_matched_structured": with_checks,
        "older_floor_diagnostic": [older_floor_check(entries, comparisons, selected) for entries in history],
        "links_confirmed": None, "unit_accuracy": None, "transfers": 0,
    }


if __name__ == "__main__":
    from study import bind, latest_checks
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("snapshot", type=Path)
    cli.add_argument("--prior", type=Path, action="append", default=[])
    group = cli.add_mutually_exclusive_group()
    group.add_argument("--checked", type=Path, help="complete main sample, not the date sample")
    group.add_argument("--ledgers", type=Path, help="complete audit, use latest attempt per listing")
    cli.add_argument("--private-output", type=Path, help="optional new, private JSONL of review pairs")
    args = cli.parse_args()
    rows = read(args.snapshot)
    history = [read(p) for p in args.prior]
    detail = latest_checks(rows, args.ledgers) if args.ledgers else bind(rows, read(args.checked)) if args.checked else {}
    print(render(benchmark(history, rows, detail)), end="")
    if args.private_output:
        import os
        os.umask(0o077)
        with args.private_output.open("x", encoding="utf-8") as file:
            for pair in pairs(rows, supplements=detail, histories=history)[1]:
                print(json.dumps(pair, ensure_ascii=False), file=file)
