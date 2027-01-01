"""Score the small post-freeze sample separately from both main samples."""
from collections import Counter
from datetime import datetime
from hashlib import sha256
import json
from pathlib import Path
import re
import sys

from cohorts import digest, final_validation, follow_up, identity_audit, key, read
from controls import BINDING_FREEZE, VISIBILITY_FREEZE
from metrics import render, score
from study import bind, latest_checks


def count_cues(records):
    return Counter(f for r in records for f, signal in r["cues"].items() if signal["status"] == "review")


def compare(rows, directory):
    groups = follow_up(rows, directory)
    checked = bind(rows, read(directory / "follow-up.jsonl"), groups=groups, require_panel=True)
    reference = {}
    for stem in ("confirmed", "dates", "validation"):
        reference.update({key(r): r for r in read(directory / (stem + ".jsonl")) if r["result"] == "matched"})
    present = {k: v for k, v in checked.items() if v["result"] == "matched"}
    result = {
        "sample_sha256": digest(checked.values()), "attempted": len(checked),
        "outcomes": Counter(v["result"] for v in checked.values()),
        "matched": len(present),
        "original_cues_for_matched": count_cues([reference[k] for k in present]),
        "current_cues": count_cues(present.values()),
        "changes": {},
    }
    for field in ("floor", "vat"):
        result["changes"][field] = {
            "statuses": Counter(reference[k][field]["status"] + " -> " + a[field]["status"]
                                for k, a in present.items()),
            "unequal_values": sum(reference[k][field].get("value") != a[field].get("value")
                                  for k, a in present.items()),
            "previous": score((reference[k][field].get("value"), a["ref"].get(field)) for k, a in present.items()),
            "current": score((a[field].get("value"), a["ref"].get(field)) for a in present.values()),
        }
    numeric = {key(r) for r in rows if re.search(r"-ul-[1-9][0-9]{0,2}$", r["url"])}
    for name, numbered in (("named_header", False), ("numeric_header", True)):
        result[name] = score((a.get("header"), a["ref"].get("street")) for k, a in present.items()
                             if (k in numeric) == numbered)
    return result


def audited(rows, directory):
    previous = latest_checks(rows, directory)
    groups = identity_audit(rows, directory)
    records = bind(rows, read(directory / "identity.jsonl"), groups=groups, require_panel=True)
    matched = [a for a in records.values() if a["result"] == "matched"]
    return {"sample_sha256": digest(records.values()), "attempted": len(records), "matched": len(matched),
            "outcomes": Counter(a["result"] for a in records.values()),
            "location": Counter(a["page_location"] for a in matched),
            "changes": {f: sum(previous[key(a)].get(f) != a.get(f) for a in matched)
                        for f in ("floor", "vat", "header", "page_location")},
            "checks": {f: score((a.get("header") if f == "street" else a[f].get("value"), a["ref"].get(f))
                                for a in matched) for f in ("floor", "vat", "street")}}


def layout(rows, directory):
    """Revisit the exact 40. Compare both parsers on each same later response."""
    groups = final_validation(rows, directory)
    original = bind(rows, read(directory / "final.jsonl"), groups=groups, require_panel=True)
    latest = bind(rows, read(directory / "layout.jsonl"), groups=groups, require_panel=True)
    previous = []
    paired = set()
    for k, item in latest.items():
        if datetime.fromisoformat(item["checked_at"]) <= datetime.fromisoformat(original[k]["checked_at"]):
            raise ValueError("out-of-order layout check")
        if item["result"] in ("unavailable", "different_url"):
            previous.append(item)
        else:
            context = {f: item[f] for f in ("group", "source", "id", "obs_id", "checked_at", "ref")}
            previous.append(context | item["frozen"][BINDING_FREEZE[:7]])
            paired.add(k)
    before = bind(rows, previous, groups=groups, require_panel=True)
    compared = ("result", "floor", "vat", "header", "page_location", "attributes")
    # A later opt-in run may have used a different reader. Only the exact
    # archived ledger can be attributed to the second release.
    manifest = json.loads((Path(__file__).parent / "inputs/inputs.json").read_text())
    archived = sha256((directory / "layout.jsonl").read_bytes()).hexdigest() == manifest["layout"]["sha256"]
    report = {"revision": BINDING_FREEZE, "revised": VISIBILITY_FREEZE if archived else None,
              "sample_sha256": digest(latest.values()), "attempted": len(latest),
              "paired_bodies": len(paired), "unavailable_without_body": len(latest) - len(paired),
              "changes_on_same_body": {f: sum(before[k].get(f) != latest[k].get(f) for k in paired)
                                       for f in compared},
              "changes_since_first_visit": {f: sum(old.get(f) != latest[k].get(f) for k, old in original.items())
                                            for f in compared if f != "attributes"}}
    for name, records in (("before", before), ("after", latest)):
        matched = [item for item in records.values() if item["result"] == "matched"]
        report[name] = {
            "outcomes": Counter(r["result"] for r in records.values()),
            "location": Counter(r["page_location"] for r in matched),
            "checks": {f: score((r.get("header") if f == "street" else r[f].get("value"), r["ref"].get(f))
                                for r in matched) for f in ("floor", "vat", "street")},
            "attributes": {field: score((r.get("attributes", {}).get(field), r["ref"]["attributes"].get(field))
                                        for r in matched if "attributes" in r["ref"])
                           for field in ("construction", "year", "commissioning", "storeys", "gas", "tec")}}
    return report


if __name__ == "__main__":
    private = Path(sys.argv[1])
    ledgers = Path(sys.argv[2])
    report = {"worker": {}}
    for stem in ("confirmed", "validation", "follow-up", "latest", "final", "identity", "combined"):
        path = private / ("worker-" + stem + ".jsonl")
        if path.exists():
            report["worker"][stem] = [json.loads(line) for line in path.read_text().splitlines()]
    if (ledgers / "follow-up.jsonl").exists():
        report["post_freeze"] = compare(read(private / "quality.v2.jsonl"), ledgers)
    if (ledgers / "identity.jsonl").exists():
        report["identity_check"] = audited(read(private / "quality.v2.jsonl"), ledgers)
    if (ledgers / "layout.jsonl").exists():
        report["layout_check"] = layout(read(private / "quality.v2.jsonl"), ledgers)
    print(render(report), end="")
