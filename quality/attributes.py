"""Reproduce the additional field checks without retaining DOM or ad copy."""
from collections import Counter
import hashlib
from pathlib import Path
import re
import sys

from cohorts import digest, key, read
from controls import BUILDING_FREEZE, SERVICE_FREEZE, DATES_FREEZE
from metrics import render, score
from study import bind, latest_checks

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "scraper"))
from listing_fields import storeys

FIELDS = ("storeys", "year", "construction", "gas", "tec")


def material_checks(rows, directory):
    """Recheck all missing structured construction fields, including other materials."""
    inventory = {key(r): r for r in rows}
    checks = []
    for stem in ("building-fields", "new-sales"):
        for r in read(directory / (stem + ".jsonl")):
            if (r["result"] == "matched" and "construction" in r["ref"]["visible"]
                    and "construction" not in r.get("attributes", {})):
                ad = inventory[key(r)]
                if ad["source"] != "imot_sale" or r["obs_id"] != ad["obs_id"] or ad["missing"]:
                    raise ValueError("unbound construction comparison")
                checks.append(ad)
    return {"remaining_construction": checks}


def new_sales(rows, directory):
    """Reserve 20 unvisited sale pages for the combined construction format."""
    excluded = {key(r) for name in ("confirmed", "dates", "validation", "cards", "card-check", "identity",
                                     "final", "follow-up", "archive-unseen", "building-fields")
                for r in read(directory / (name + ".jsonl"))}
    available = sorted(
        (r for r in rows if r["source"] == "imot_sale" and key(r) not in excluded
         and not r["missing"] and r["price"] and r["area"] and not r["price_from"] and not r["max_area"]),
        key=lambda r: hashlib.sha256(("building-v1/" + "/".join(key(r))).encode()).digest())
    sample = []
    kinds = ("Office", "Shop", "Заведение", "Склад")
    for kind in (*kinds, "other"):
        sample.extend([r for r in available if (r["kind"] if r["kind"] in kinds else "other") == kind][:4])
    return {"new_sale_formats": sample}


def building_checks(rows, directory):
    observed = read(directory / "archive-unseen.jsonl")
    by_id = {key(r): r for r in rows}
    checks = []
    for r in observed:
        if r["result"] != "matched" or not {"other", "other_construction_format"}.intersection(r["ref"]["visible"]):
            continue
        ad = by_id[key(r)]
        if r["obs_id"] != ad["obs_id"] or ad["missing"] or ad["source"] not in ("imot", "imot_sale"):
            raise ValueError("archive check changed")
        checks.append(ad)
    return {"building_formats": checks}


def old_levels(checked):
    # A replay on the literal short, labelled field. The original HTML was
    # not retained. The value is independent of the number of storeys.
    cases = []
    for r in checked.values():
        if r["result"] != "matched":
            continue
        label = r["ref"].get("floor_label")
        reference = re.search(r" от ([1-9][0-9]?)$", label or "")
        total = int(reference[1]) if reference else None
        predicted = storeys(label) if r["floor"]["status"] == "structured" else None
        cases.append((predicted, total))
    return {"saved": score((None, t) for _, t in cases), "label_replay": score(cases)}


def combined_report(checked):
    eligible = [r for r in checked.values() if r["result"] == "matched" and "attributes" in r["ref"]]
    return {
        "label_comparison": old_levels(checked),
        "probes": len(eligible), "ads_with_evidence": sum(bool(r.get("attributes")) for r in eligible),
        "comparison": {field: score((r.get("attributes", {}).get(field), r["ref"]["attributes"].get(field))
                                    for r in eligible) for field in (*FIELDS, "commissioning")},
    }


def report(rows, directory, archive=None):
    checked = latest_checks(rows, directory)
    results = {"label_comparison": old_levels(checked)}
    if not (directory / "building-fields.jsonl").exists():
        return results
    tests = [("format_check", "building-fields", BUILDING_FREEZE, building_checks, FIELDS)]
    if (directory / "new-sales.jsonl").exists():
        tests.append(("new_sales", "new-sales", SERVICE_FREEZE, new_sales, (*FIELDS, "commissioning")))
    if (directory / "materials.jsonl").exists():
        tests.append(("materials", "materials", DATES_FREEZE, material_checks, (*FIELDS, "commissioning")))
    if archive and (directory / "new-sales.jsonl").exists():
        from combined import checked as all_checks
        results["combined"] = combined_report(all_checks(rows, directory, archive))
    for name, file, base, groups, fields in tests:
        records = bind(rows, read(directory / (file + ".jsonl")), groups=groups(rows, directory), require_panel=True)
        results[name] = paired_comparison(records, base[:7], fields)
    return results


def paired_comparison(records, revision, fields):
    paired = [r for r in records.values() if r["result"] == "matched"
              and r["frozen"][revision]["result"] == "matched"]
    comparison = {}
    for field in fields:
        reference = [r["ref"].get("attributes", {}).get(field) for r in paired]
        comparison[field] = {
            "saved": score((None, v) for v in reference),
            "before": score((r["frozen"][revision].get("attributes", {}).get(field), v)
                            for r, v in zip(paired, reference)),
            "after": score((r.get("attributes", {}).get(field), v) for r, v in zip(paired, reference)),
        }
    return {
        "sha256": digest(records.values()), "attempted": len(records), "paired": len(paired),
        "outcomes": Counter(r["result"] for r in records.values()),
        "visible": Counter(field for r in paired for field in r["ref"].get("visible", [])),
        "unchanged": {f: sum(r.get(f) == r["frozen"][revision].get(f) for r in paired)
                      for f in ("floor", "vat", "header", "page_location")},
        "comparison": comparison,
    }


if __name__ == "__main__":
    print(render(report(read(sys.argv[1]), Path(sys.argv[2]), Path(sys.argv[3]) if len(sys.argv) > 3 else None)), end="")
