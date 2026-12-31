"""Recompute all paired field scores from an anonymous frequency table.

No network, database, ad IDs or raw material required. A blank comparison
label never counts as a true negative. A disagreement is a wrong emission,
not a verified real-world error by the person who advertised the property.
"""
import argparse
from collections import Counter
import json
from pathlib import Path

BINARY = {"included", "excluded"}
VAT = BINARY | {"not_charged"}
STAGES = ("saved", "panel_floor", "panel_binary", "panel_treatment", "conflict_guard", "with_text", "screened",
          "undisputed_structured")
STREETS = ("shop_url", "commercial_letters", "commercial_dates", "dictionary_only")


def ratio(hits, total):
    return round(hits / total, 6) if total else None


def score(pairs):
    """Pairs are (prediction, reference). Never use truthiness for level zero."""
    stats = dict(n=0, labelled=0, predictions=0, exact=0, wrong=0, missed=0, unsupported=0)
    for result, label in pairs:
        stats["n"] += 1
        stats["labelled"] += label is not None
        stats["predictions"] += result is not None
        if result is None:
            stats["missed"] += label is not None
        elif label is None:
            stats["unsupported"] += 1
        elif result == label and type(result) is type(label):
            stats["exact"] += 1
        else:
            stats["wrong"] += 1
    stats["coverage"] = ratio(stats["predictions"], stats["n"])
    stats["agreement_on_labelled_predictions"] = ratio(stats["exact"], stats["exact"] + stats["wrong"])
    stats["recall_on_labels"] = ratio(stats["exact"], stats["labelled"])
    return stats


def fields(record, stage):
    """Counterfactual overlays. Never mutate the saved catalogue."""
    step = STAGES.index(stage)
    before = record["floor"], record["vat"]
    if not step or record["outcome"] != "matched":
        return before
    picked = []
    for field, saved in zip(("floor", "vat"), before):
        status, value = record[field + "_status"], record[field + "_result"]
        candidate = record[field + "_panel"]
        if field == "vat" and (step < 2 or (step == 2 and candidate not in BINARY)):
            candidate = None
        if step >= 4:
            candidate = value if status == "structured" or (step in (5, 6) and status == "text") else None
        if step >= 6 and (status == "conflict" or (value is not None and saved not in (None, value))):
            picked.append(None)
        else:
            picked.append(saved if saved is not None else candidate)
    return tuple(picked)


def street(record, stage):
    if stage == "shop_url":
        return record["old_road"]
    if stage == "commercial_letters" and record["date"]:
        return None
    if stage == "dictionary_only" and not record["unique_road"]:
        return None
    return record["road"]


def field_scores(records, stage):
    chosen = [(*fields(r, stage), r) for r in records]
    return {
        "n": len(records),
        "floors": sum(f is not None for f, v, r in chosen),
        "added_floors": sum(f is not None and r["floor"] is None for f, v, r in chosen),
        "ground": sum(f == 0 for f, v, r in chosen),
        "binary_vat": sum(v in BINARY for f, v, r in chosen),
        "treatments": sum(v in VAT for f, v, r in chosen),
        "not_charged": sum(v == "not_charged" for f, v, r in chosen),
        "added_treatments": sum(v in VAT and not r["vat"] for f, v, r in chosen),
        "pins": sum(r["pin"] for f, v, r in chosen),
        "all_three": sum(r["pin"] and f is not None and v in VAT for f, v, r in chosen),
        "matched_floor": score((f, r["floor_ref"]) for f, v, r in chosen if r["outcome"] == "matched"),
        "matched_vat": score((v, r["vat_ref"]) for f, v, r in chosen if r["outcome"] == "matched"),
    }


def samples(records):
    """Matched comparison labels are from an alternative reading of the same portal."""
    accepted = [r for r in records if r["outcome"] == "matched"]
    return {
        "outcomes": Counter(r["outcome"] for r in records),
        "current_location": Counter(r["location"] for r in accepted),
        "floor_status": Counter(r["floor_status"] for r in accepted),
        "vat_status": Counter(r["vat_status"] for r in accepted),
        "field_stages": {s: field_scores(records, s) for s in STAGES},
        "street_stages": {
            s: {"coverage_n": sum(street(r, s) is not None for r in records),
                "matched": score((street(r, s), r["road_ref"]) for r in accepted)} for s in STREETS
        },
        "initial_floor": score((r["first_floor"], r["floor_ref"]) for r in accepted if r["first_matched"]),
        "initial_vat": score((r["first_vat"], r["vat_ref"]) for r in accepted if r["first_matched"]),
        "structured_floor": score((r["floor_result"] if r["floor_status"] == "structured" else None,
                                   r["floor_ref"]) for r in accepted),
        "structured_vat": score((r["vat_result"] if r["vat_status"] == "structured" else None,
                                 r["vat_ref"]) for r in accepted),
        "new_structured_floor": score((r["floor_result"] if r["floor_status"] == "structured" else None,
                                       r["floor_ref"]) for r in accepted if r["floor"] is None),
        "new_structured_vat": score((r["vat_result"] if r["vat_status"] == "structured" else None,
                                     r["vat_ref"]) for r in accepted if r["vat"] is None),
    }


def cards(rows):
    checked = [r for r in rows if r["detail"] == "matched"]
    return {
        "n": len(rows),
        "matched": len(checked),
        "saved_vs_legacy_disagree": sum(r["saved"] != r["before"] for r in rows),
        "before": score((r["before"], r["ref"]) for r in rows),
        "after": score((r["after"], r["ref"]) for r in rows),
        "matched_before": score((r["before"], r["ref"]) for r in checked),
        "matched_after": score((r["after"], r["ref"]) for r in checked),
        "matched_vat": score((r["vat"], r["ref_vat"]) for r in checked),
        "matched_new": score((r["after"], r["ref"]) for r in checked if r["before"] is None),
    }


def compress(records):
    # Sort groups by coded fields, destroying the source and page order.
    keys = sorted(records[0])
    counts = Counter(json.dumps([r[k] for k in keys], ensure_ascii=False, separators=(",", ":"))
                     for r in records)
    return {"columns": ["count", *keys],
            "cells": [[n, *json.loads(k)] for k, n in sorted(counts.items())]}


def expand(table):
    tag, *names = table["columns"]
    if tag != "count" or "count" in names or not names or len(set(names)) != len(names):
        raise ValueError("invalid frequency table")
    for n, *values in table["cells"]:
        if type(n) is not int or n < 1:
            raise ValueError("invalid frequency")
        for _ in range(n):
            yield dict(zip(names, values, strict=True))


def compute(tables):
    observations = list(expand(tables["details"]))
    groups = sorted({r["group"] for r in observations})
    result = {
        "cards": cards(list(expand(tables["cards"]))),
        "details": {g: samples([r for r in observations if r["group"] == g]) for g in groups},
        "main_matched": samples([r for r in observations
                                 if r["group"] != "date_streets" and r["outcome"] == "matched"]),
    }
    if "validation" in tables:
        holdout = list(expand(tables["validation"]))
        result["validation"] = {g: samples([r for r in holdout if r["group"] == g])
                                for g in sorted({r["group"] for r in holdout})}
        result["unseen_matched"] = samples([r for r in holdout
                                           if r["group"] != "numbered_streets" and r["outcome"] == "matched"])
    if "latest" in tables:
        rows = list(expand(tables["latest"]))
        result["latest"] = {name: samples(group) for name, group in (
            ("pilot", [r for r in rows if r["group"] == "pilot"]),
            ("attempted", [r for r in rows if r["outcome"] != "not_checked"]),
            ("inventory", rows))}
    if "paired" in tables:
        result["paired"] = {rev: samples(list(expand(table))) for rev, table in tables["paired"].items()}
    if "separate_cards" in tables:
        separate = list(expand(tables["separate_cards"]))
        result["separate_cards"] = {s: field_scores(separate, s) for s in ("saved", "undisputed_structured")}
    if "combined" in tables:
        rows = list(expand(tables["combined"]))
        result["combined"] = {name: samples(group) for name, group in (
            ("inventory", rows), ("attempted", [r for r in rows if r["outcome"] != "not_checked"]),
            ("matched", [r for r in rows if r["outcome"] == "matched"]),
            ("pilot", [r for r in rows if r["group"] == "pilot"]),
            ("rent", [r for r in rows if r["market"] == "rent"]),
            ("sale", [r for r in rows if r["market"] == "sale"]))}
    return result


def render(data):
    """Keep anonymous cells and score vectors on one diffable line each."""
    def compact(value):
        return json.dumps(value, ensure_ascii=False, sort_keys=True, allow_nan=False)

    def format_node(value, indent):
        if not isinstance(value, (dict, list, tuple)) or not value:
            return compact(value)
        obj = isinstance(value, dict)
        fields = value.values() if obj else value
        if not any(isinstance(v, (dict, list, tuple)) for v in fields):
            inline = compact(value)
            if len(inline) <= 480:
                return inline
        following = indent + "  "
        if obj:
            lines = [following + compact(str(k)) + ": " + format_node(v, following)
                     for k, v in sorted(value.items())]
        else:
            lines = [following + format_node(v, following) for v in value]
        return ("{" if obj else "[") + "\n" + ",\n".join(lines) + "\n" + indent + ("}" if obj else "]")

    return format_node(data, "") + "\n"


if __name__ == "__main__":
    root = Path(__file__).parent / "results"
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--table", type=Path, default=root / "observations.json")
    parser.add_argument("--check", action="store_true", help="compare with the committed aggregate output")
    args = parser.parse_args()
    output = render(compute(json.loads(args.table.read_text())))
    if args.check:
        if output != (root / "outcomes.json").read_text():
            raise SystemExit("metric mismatch")
        print("All field, card and street scores reproduced.")
    else:
        print(output, end="")
