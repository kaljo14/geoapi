"""How often would term matching recover an ad ID that we deliberately hid?

Within one source over time only. Never train a linker from this proxy. In
particular, changing an ID may just be a repost, and retaining one proves
nothing about an entrance. Both directions must select a unique candidate.
"""
from collections import Counter, defaultdict
from decimal import Decimal

from cohorts import key, shop
from links import assess, district, eligible
from metrics import ratio


def bucket(row):
    return row["source"], row["market"], row["kind"], district(row)


def shape(row):
    return Decimal(row["area"]), Decimal(row["price"])


def partitions(before, after):
    """Only symmetric features. No IDs, timestamps, URL equality or raw text."""
    inventory = defaultdict(list)
    for j, r in enumerate(after):
        inventory[bucket(r)].append((j, r, shape(r)))
    stages = {name: [] for name in ("near", "exact", "consistent", "vat_state", "supported",
                                    "same_street", "both_fields")}
    for i, a in enumerate(before):
        size = shape(a)
        for j, b, other in inventory[bucket(a)]:
            if any(20 * abs(x-y) > max(x, y) for x, y in zip(size, other)):
                continue
            edge = (i, j)
            stages["near"].append(edge)
            if size != other:
                continue
            stages["exact"].append(edge)
            agreement = assess(a, b, {})
            if agreement["conflicts"]:
                continue
            stages["consistent"].append(edge)
            if not agreement["vat_state_equal"]:
                continue
            stages["vat_state"].append(edge)
            if not (agreement["known_floor_equal"] or agreement["known_vat_equal"] or agreement["nearby_pins"]):
                continue
            stages["supported"].append(edge)
            if a["clue"] and a["clue"] == b["clue"]:
                stages["same_street"].append(edge)
            if agreement["known_floor_equal"] and agreement["known_vat_equal"]:
                stages["both_fields"].append(edge)
    return stages


def mutual(edges):
    left = Counter(i for i, j in edges)
    right = Counter(j for i, j in edges)
    return {i: j for i, j in edges if left[i] == 1 and right[j] == 1}


def benchmark(previous, latest):
    before, after = ([r for r in rows if eligible(r)] for rows in (previous, latest))
    right = {key(r): j for j, r in enumerate(after)}
    same = {i: right[key(r)] for i, r in enumerate(before) if key(r) in right}
    stages = partitions(before, after)
    measured = {}
    for name, edges in stages.items():
        # Deliberately remove *all* true ad-ID edges and check how many
        # apparently unique matches the same rule still invents.
        wrong_edges = [(i, j) for i, j in edges if same.get(i) != j]
        measured[name] = (edges, mutual(edges), mutual(wrong_edges))
    groups = {
        "all": set(range(len(before))),
        "rent": {i for i, r in enumerate(before) if r["market"] == "rent"},
        "sale": {i for i, r in enumerate(before) if r["market"] == "sale"},
        "pilot": {i for i, r in enumerate(before) if shop(r)},
        "other_sources": {i for i, r in enumerate(before) if r["source"] not in ("imot", "imot_sale")},
    }
    results = {}
    for name, indexes in groups.items():
        recoverable = len(indexes.intersection(same))
        out = {"eligible": len(indexes), "same_id_present": recoverable,
               "no_id_counterpart": len(indexes) - recoverable, "stages": {}}
        for stage, (edges, selected, stripped) in measured.items():
            hints = indexes.intersection(selected)
            correct = sum(selected[i] == same.get(i) for i in hints)
            out["stages"][stage] = {
                "candidate_edges": sum(i in indexes for i, _ in edges),
                "mutual": len(hints), "same_id": correct, "wrong_id": len(hints) - correct,
                "wrong_id_when_absent": len(hints.difference(same)),
                "coverage": ratio(len(hints), len(indexes)),
                "agreement_with_id": ratio(correct, len(hints)),
                "recall_of_present_ids": ratio(correct, recoverable),
                "wrong_id_if_all_true_edges_removed": len(indexes.intersection(stripped)),
            }
        results[name] = out
    return results
