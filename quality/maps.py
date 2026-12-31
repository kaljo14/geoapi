"""Measure grouped listings with the actual frontend map validator, offline."""
import io
import json
import subprocess
import sys
import tarfile
import tempfile
from collections import Counter
from contextlib import contextmanager
from pathlib import Path

from cohorts import panels, read
from edges import exact_triangle, probes
from metrics import render

import api

FRONTEND_BASE = "f54d1b448420ea3bf5e186c4000c13044e0042dd"
FRONTEND_TERMS = "16b3545a61c1be4291962cba77b80a57d65dca58"
FRONTEND_WAIT = "414fa1f68fecd3965083dbf8cb7ba6694c32e569"


@contextmanager
def original(frontend, revision=FRONTEND_BASE):
    """Use a pinned source tree with the same installed runtime packages."""
    data = subprocess.check_output(
        ["git", "archive", revision, "src", "tests/source-loader.mjs", "local/location-report.mjs",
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


def pin_controls(frontend):
    shapes = json.loads((Path(frontend) / "src/api/pinAreas.json").read_text())
    # Exact vertices exercise the half-open boundary test, including holes.
    # A vertex may be inside or outside. The browser remains the reference.
    for label, rings in shapes:
        for ring in rings:
            for x, y in ring[:-1]:
                yield {"district": label, "lng": x, "lat": y, "raw": True}
        for x, y in ((23.322, 42.693), (23.5, 42.75), (0, 0)):
            yield {"district": label.replace(" ", "\xa0"), "lng": x, "lat": y, "raw": True}
    for label in ("", "Център", "ж.к. Люлин 9", "кв. Овча купел", "Zone B-5", "Люлин 1-2",
                  "Младост", "Бистрица", "Village of German", "Хладилника", "City Bankya"):
        for i in range(-12, 13):
            for j in range(-12, 13):
                yield {"district": label, "lng": 23.322+i/82, "lat": 42.693+j/111, "raw": True}


def validate_pins(private, frontend, base):
    rules = subprocess.check_output(["node", str(Path(frontend) / "local/export-market-pins.mjs")])
    if rules != (api.ROOT / "internal/handler/commercial_pins.json").read_bytes():
        raise ValueError("the browser and API pin policies differ")
    controls = list(pin_controls(frontend))
    cases = {db: api.points(read(path)) for db in ("quality", "early", "prior")
             if (path := private / (db + ".v2.jsonl")).is_file()}
    handler = api.expressions(controls + [item for sample in cases.values() for item in sample])
    decisions = iter(handler["decisions"])
    edges = []
    path = private / "edges.json"
    if path.is_file():
        for (group, ring, x, y), covers in zip(probes(), json.loads(path.read_text()), strict=True):
            if not isinstance(covers, bool):
                raise ValueError("unscored PostGIS probe")
            edges.append([group, ring, x, y, covers, exact_triangle(ring, x, y)])
    data = json.dumps({"aliases": handler["aliases"], "controls": controls,
                       "edges": edges,
                       "expected": [next(decisions) for _ in controls],
                       "snapshots": {db: [next(decisions) for _ in sample] for db, sample in cases.items()}})
    script = Path(__file__).with_name("map-timing.mjs")
    with original(frontend, FRONTEND_WAIT) as middle:
        results = {stage: json.loads(subprocess.check_output(
            ["node", str(script), str(private), str(directory)], input=data, text=True))
            for stage, directory in (("before", base), ("wait", middle), ("after", frontend))}
    for stage, group in results.items():
        if group["controls"]["different_reasons"]:
            raise ValueError(f'boundary policy mismatch in {stage}: {group["controls"]}')
        if group["boundary"]["false_positive"] or (stage == "after" and group["boundary"]["missed"]):
            raise ValueError("unexpected drawn area membership")
        if stage == "after" and any(r["false_positive"] or r["missed"] for r in group["slopes"].values()):
            raise ValueError("inconsistent sloping edge membership")
        for db in cases:
            rows = group[db]
            if rows["disagreement"] or rows["aliasChange"]:
                raise ValueError("pin disagreement on " + db)
            for market in ("rent", "sale"):
                item = rows[market]
                if item["after"]["lost"] or item["after"]["mapped"] != item["before"]["mapped"]:
                    raise ValueError("inconsistent mapped and unplaced partition")
                if item["saved"]:
                    for event in ("ready", "delayed", "pending_tiles", "late_style_pending_tiles"):
                        draw = item[event]
                        supported = event == "ready" or stage == "after" or (stage == "wait" and event == "delayed")
                        if draw["incorrect"] or draw["calls"] != 1 or (draw["missing"] and supported):
                            raise ValueError("unexpected marker result in " + db)
    for db in cases:
        path = private / (db + ".pins.json")
        # A standalone UI-only run may lack the PostGIS query outputs.
        if not path.is_file():
            continue
        rows = json.loads(path.read_text())
        if len(rows) != 4 or len({(r["stage"], r["market"]) for r in rows}) != 4:
            raise ValueError("incomplete SQL comparison on " + db)
        for r in rows:
            stage, market = r["stage"], r["market"]
            ui = results[stage][db][market]
            if (r["offers"] != ui["active"] or r["mapped"] != ui[stage]["api_mapped"]
                    or r["unplaced"] != ui[stage]["api_unplaced"]
                    or any(r[k] != ui[stage][k] for k in ("false_mapped", "false_unplaced"))
                    or (stage == "after" and (r["polygon_error"] or r["polygon_members"] != r["mapped"]))):
                raise ValueError("filter mismatch on " + db)
            ui["sql"] = {k: v for k, v in r.items() if k not in ("stage", "market")}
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
    summary["pin_validation"] = validate_pins(private, frontend, base)
    evaluate = Path(__file__).with_name("similar.mjs")
    with original(frontend, FRONTEND_TERMS) as terms:
        summary["local_hints"] = {stage: json.loads(subprocess.check_output(
            ["node", str(evaluate), str(private), str(directory)], text=True))
            for stage, directory in (("before", base), ("terms", terms), ("after", frontend))}
    for db, groups in summary["local_hints"]["after"].items():
        for market, counts in groups.items():
            earlier = summary["local_hints"]["before"][db][market]
            if (counts["offers"] != earlier["offers"] or counts["pairs"] > earlier["pairs"]
                    or any(counts[k] for k in ("asymmetric", "subset_disagreements", "same_portal",
                                               "multi_candidate", "known_vat_mismatch", "missing", "hidden"))):
                raise ValueError("unexpected commercial hint from " + db)
    return summary


if __name__ == "__main__":
    private = Path(sys.argv[1])
    frontend = Path(sys.argv[2])
    with original(frontend) as base:
        print(render(all_maps(private, frontend, base)), end="")
