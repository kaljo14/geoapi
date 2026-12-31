"""Score the small post-freeze sample separately from both main samples."""
from collections import Counter
import json
from pathlib import Path
import re
import sys

from cohorts import digest, follow_up, key, read
from metrics import render, score
from study import bind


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


if __name__ == "__main__":
    private = Path(sys.argv[1])
    ledgers = Path(sys.argv[2])
    report = {"worker": {}}
    for stem in ("confirmed", "validation", "follow-up"):
        path = private / ("worker-" + stem + ".jsonl")
        if path.exists():
            report["worker"][stem] = [json.loads(line) for line in path.read_text().splitlines()]
    if (ledgers / "follow-up.jsonl").exists():
        report["post_freeze"] = compare(read(private / "quality.v2.jsonl"), ledgers)
    print(render(report), end="")
