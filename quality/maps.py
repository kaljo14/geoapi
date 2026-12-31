"""Measure grouped listings with the actual frontend map validator, offline."""
from collections import Counter
import json
from pathlib import Path
import subprocess
import sys

from cohorts import panels, read
from metrics import render


def report(frontend, rows):
    # Input goes to the local Node process only. Do not retain coordinates.
    lines = (json.dumps([r["source"], r["id"], r["district"], r["lng"], r["lat"], None, None])
             for r in rows)
    program = Path(frontend) / "local/location-report.mjs"
    data = subprocess.run(["node", str(program)], check=True, input="\n".join(lines),
                          capture_output=True, text=True)
    records = [json.loads(s) for s in data.stdout.splitlines()]
    result = {}
    for r in records:
        if not r["source"].startswith("All "):
            continue
        result[r["source"].split()[1]] = {k: r[k] for k in ("active", "saved", "visible", "areaOnly", "unmatched")}
        if r["active"] != r["visible"] + r["areaOnly"] + r["unmatched"]:
            raise ValueError("non-exclusive map coverage")
    if len(rows) != sum(r["active"] for r in result.values()):
        raise ValueError("incomplete map projection")
    return result


def compare(rows, frontend, base=None):
    results = {"after": report(frontend, rows)}
    if base:
        results["before"] = report(base, rows)
        for group, now in results["after"].items():
            old = results["before"][group]
            if any(old[k] != now[k] for k in ("active", "saved", "visible")):
                raise ValueError("area aliases should never change the inventory or pins")
    return results


if __name__ == "__main__":
    private = Path(sys.argv[1])
    summary = {}
    for db in ("quality", "early", "prior"):
        file = private / (db + ".v2.jsonl")
        if file.is_file():
            rows = read(file)
            args = sys.argv[2:]
            summary[db] = compare(rows, *args)
            counts = Counter(r["district"] for r in rows if not r["pin"])
            summary[db]["explicit_zone_labels"] = {k: counts[k] for k in ("ПЗ Хладилника", "ПЗ Илиянци", "ж.гр.Зоопарк")}
            if db == "quality":
                for sample in ("pilot", "small", "pilot_core", "shops"):
                    summary[sample] = compare(panels(rows)[sample], *args)
    if "quality" not in summary:
        raise ValueError("missing current snapshot")
    print(render(summary), end="")
