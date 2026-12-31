"""Measure grouped listings with the actual frontend map validator, offline."""
from collections import Counter
from contextlib import contextmanager
import io
import json
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile

from cohorts import panels, read
from metrics import render

FRONTEND_BASE = "f54d1b448420ea3bf5e186c4000c13044e0042dd"


@contextmanager
def original(frontend):
    """Use a pinned source tree with the same installed runtime packages."""
    data = subprocess.check_output(
        ["git", "archive", FRONTEND_BASE, "src", "tests/source-loader.mjs", "local/location-report.mjs",
         "package.json"], cwd=frontend)
    with tempfile.TemporaryDirectory() as tmp:
        with tarfile.open(fileobj=io.BytesIO(data), mode="r:") as archive:
            archive.extractall(tmp, filter="data")
        (Path(tmp) / "node_modules").symlink_to(Path(frontend).resolve() / "node_modules", target_is_directory=True)
        yield tmp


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


def all_maps(private, frontend, base):
    summary = {}
    for db in ("quality", "early", "prior"):
        file = private / (db + ".v2.jsonl")
        if file.is_file():
            rows = read(file)
            summary[db] = compare(rows, frontend, base)
            counts = Counter(r["district"] for r in rows if not r["pin"])
            summary[db]["explicit_zone_labels"] = {k: counts[k] for k in ("ПЗ Хладилника", "ПЗ Илиянци", "ж.гр.Зоопарк")}
            if db == "quality":
                for sample in ("pilot", "small", "pilot_core", "shops"):
                    summary[sample] = compare(panels(rows)[sample], frontend, base)
    if "quality" not in summary:
        raise ValueError("missing current snapshot")
    evaluate = Path(__file__).with_name("similar.mjs")
    summary["local_hints"] = {stage: json.loads(subprocess.check_output(
        ["node", str(evaluate), str(private), str(directory)], text=True))
        for stage, directory in (("before", base), ("after", frontend))}
    for db, groups in summary["local_hints"]["after"].items():
        for market, counts in groups.items():
            earlier = summary["local_hints"]["before"][db][market]
            if (counts["offers"] != earlier["offers"] or counts["pairs"] > earlier["pairs"]
                    or any(counts[k] for k in ("asymmetric", "subset_disagreements", "same_portal",
                                               "multi_candidate", "known_vat_mismatch", "missing"))):
                raise ValueError("unexpected commercial hint from " + db)
    return summary


if __name__ == "__main__":
    private = Path(sys.argv[1])
    frontend = Path(sys.argv[2])
    with original(frontend) as base:
        print(render(all_maps(private, frontend, base)), end="")
