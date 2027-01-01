"""Build a self-contained HTML reader from aggregate counts, without network I/O."""
import argparse
from collections import Counter
from datetime import datetime
from html import escape
import json
from pathlib import Path

from metrics import STAGES, compute, ratio

HERE = Path(__file__).resolve().parent
SCOPES = (
    ("pilot", "Shop pilot", "Sofia shops for rent, 50–150 m² and up to €2,000 per month."),
    ("inventory", "Whole city", "The 28 commercial listing types in the city search, after grouping."),
    ("rent", "Rentals", "Commercial rental offers in Sofia, including the shop pilot."),
    ("sale", "Sales", "Commercial sale offers in Sofia. All are from a single portal."),
    ("attempted", "Checks", "Every distinct offer in the combined detail study, including failed matches."),
    ("matched", "Matched", "Only the offers with stable, readable detail checks. A selected sample."),
)
STEPS = (
    ("Saved catalogue", "The original saved fields on this exact set of offers."),
    ("Add the level panel", "Read the labelled unit level, including ground floor. No contradiction check yet."),
    ("Add binary VAT notes", "Include price notes saying VAT is included or excluded."),
    ("Separate non-charge", "Keep explicit non-charge distinct from the other two treatments."),
    ("Block new conflicts", "Withhold new values when another part of the listing conflicts. Keep original saved fields."),
    ("Try text-only notes", "Experimental. A provisional statement may be missing an independent label."),
    ("Screen saved values", "Hide disputed saved values. This experiment still includes provisional text."),
    ("Structured, undisputed", "Keep undisputed saved fields and new structured evidence. Withhold text-only claims."),
)
CHALLENGES = {
    "reviewer": ("Initial independent review", "The reviewer supplied examples before seeing the results. "
                 "Two valid level phrases remain withheld because they refer to a different type of space in a shop ad."),
    "common": ("Original collector tests", "Five portals. Includes floors, map widgets and competing addresses."),
    "new_fields_only": ("New detail fields", "The original release had no equivalent reader. "
                        "A missing comparison is shown as a dash."),
    "context": ("Bulgarian context", "Check negation, ranges, boilerplate and which premises a statement describes."),
    "availability": ("Availability and streets", "A different or unavailable property must not supply a street."),
    "terms": ("Price and VAT", "Check periods, competing amounts and which price a tax note applies to."),
    "transfer": ("Sales with a tenant", "A leased space may be for sale even when it cannot be rented again."),
    "binding": ("Transaction and layout", "These cases include repeated keys, different transaction types and "
                "hidden price terms. The duplicate-key subset scores the commercial fields only."),
    "visibility": ("Visible contradictions", "A hidden element must not erase a visible withdrawal or a conflicting label."),
    "independent": ("Independent page checks", "The reviewer tested the terms and location readers together."),
    "graph": ("Nested offers", "A second structured offer can disqualify an apparent match. Both readers also "
              "withhold a valid building mentioned after a cancelled meeting."),
    "secondary": ("Five portal layouts", "Hidden or partial floors, ambiguous maps and incompatible offer identities."),
    "portals": ("Independent portal checks", "Includes a map with different latitudes in two attributes."),
    "cache": ("Address detail cache", "An unwritable cache should not discard a valid reading. "
              "An outdated or wrong-offer cache entry must not supply a floor."),
}


def count(n):
    if type(n) is not int or n < 0:
        raise ValueError("expected an unsigned count")
    return n


def display(n):
    return f"{count(n):,}"


def decisions(table):
    """Reduce assertion-level outcomes without pooling the overlapping test suites."""
    marks = Counter()
    for family, outcomes in table.items():
        if isinstance(outcomes, dict):
            marks.update({k: count(v) for k, v in outcomes.items()})
        else:
            marks[family.rsplit("_", 1)[-1]] += count(outcomes)
    if not marks or set(marks) - {"TP", "FP", "TN", "FN"}:
        raise ValueError("unscored test outcome")
    tp, fp, tn, fn = (marks[k] for k in ("TP", "FP", "TN", "FN"))
    n = tp + fp + tn + fn
    return {"cases": n, "TP": tp, "FP": fp, "TN": tn, "FN": fn,
            "assertion_coverage": ratio(tp + fp, n), "decision_accuracy": ratio(tp + tn, n),
            "precision": ratio(tp, tp + fp), "recall": ratio(tp, tp + fn), "false_positive_rate": ratio(fp, fp + tn)}


def compare_challenges(report):
    if set(report) != set(CHALLENGES):
        raise ValueError("challenge index mismatch")
    result = {}
    for family in CHALLENGES:
        data = report[family]
        before = None if family == "new_fields_only" else decisions(data["before"])
        after = decisions(data if before is None else data["after"])
        if before and (before["cases"] != after["cases"] or before["TP"] + before["FN"] != after["TP"] + after["FN"]):
            raise ValueError("test populations changed")
        result[family] = {"revision": data.get("revision"), "before": before, "after": after}
    return result


def challenge_controls(report):
    options, values = [], []
    for family, data in compare_challenges(report).items():
        name, note = CHALLENGES[family]
        revision = data["revision"]
        if revision is not None:
            if len(revision) != 40 or set(revision) - set("0123456789abcdef"):
                raise ValueError("invalid test revision")
            note += " Earlier revision " + revision[:7] + "."
        options.append(f'<option value="{family}" data-caption="{escape(note)}">{escape(name)}</option>')
        values.append([None if table is None else [table[k] for k in ("TP", "FP", "TN", "FN")]
                       for table in (data["before"], data["after"])])
    return {"CHALLENGES": "".join(options), "MATRICES": json.dumps(values, separators=(",", ":"))}


def scan_controls(report):
    """Only numeric bounds and formatted UTC scan times can reach the reader."""
    rows = []
    total = 0
    labels = {"imot": "Rentals", "imot_sale": "Sales"}
    methods = ["direct", "clocks", "policy"]
    for source, series in report["sources"].items():
        total += count(series["scans"])
        for r in series["history"]:
            time = datetime.fromisoformat(r["observed"])
            if time.utcoffset().total_seconds() or time.year != 2026 or time.month != 12:
                raise ValueError("unexpected historical period")
            proof = [None, "checkpoint", "clocks", "policy"].index(r["complete_by"])
            n = count(r["manifest"])
            values = []
            for field in ("commercial", "shops", "floor", "vat", "street"):
                low, high = 0, n
                ranges = []
                for step in methods:
                    a, b = map(count, r["bounds"][step][field])
                    if not low <= a <= b <= high:
                        raise ValueError("inconsistent observation intervals")
                    ranges.append([a, b])
                    low, high = a, b
                values.append(ranges)
            rows.append((time, labels[source], [count(r["direct"]), n, proof, values]))
    rows.sort()
    options = "".join(f'<option value="{i}">{t:%d Dec · %H:%M} UTC · {label}</option>'
                      for i, (t, label, _) in enumerate(rows))
    data = [v for _, _, v in rows]
    additional = sum(v[2] in (1, 2) for v in data)
    if len(report["reconstructed_scans"]) != additional:
        raise ValueError("unverified scan totals")
    return {"SCANS": options, "BOUNDS": json.dumps(data, separators=(",", ":")),
            "RUNS": display(total), "ORIGINAL": display(total - len(rows)), "GAPS": display(len(rows)),
            "RECONCILED": display(total - len(rows) + additional)}


def compact(data):
    # Only send whitelisted, numeric fields to the local viewer.
    result = {}
    for scope, _, _ in SCOPES:
        sample = data[scope]
        by_step = []
        for stage in STAGES:
            row = sample["field_stages"][stage]
            cell = {k: count(row[k]) for k in (
                "n", "floors", "binary_vat", "not_charged", "treatments", "pins", "all_three", "ground")}
            for name in ("matched_floor", "matched_vat"):
                ref = row[name]
                cell[name] = {k: count(ref[k]) for k in ("n", "exact", "labelled", "wrong", "unsupported")}
                if ref["exact"] + ref["wrong"] + ref["missed"] != ref["labelled"]:
                    raise ValueError("inconsistent label counts")
            if (cell["n"] != sum(sample["outcomes"].values())
                    or cell["treatments"] != cell["binary_vat"] + cell["not_charged"]
                    or cell["all_three"] > min(cell["floors"], cell["treatments"], cell["pins"])
                    or cell["matched_floor"]["n"] != cell["matched_vat"]["n"]
                    or any(cell[k] > cell["n"] for k in ("floors", "pins", "treatments"))):
                raise ValueError("inconsistent coverage")
            by_step.append(cell)
        result[scope] = by_step
    return result


def build(root):
    def load(name):
        return json.loads((root / (name + ".json")).read_text(encoding="utf-8"))

    recalculated = compute(load("observations"))
    if recalculated != load("outcomes"):
        raise ValueError("field scores are out of date")
    data = compact(recalculated["combined"])
    api = {r["sample"]: r for r in load("followup")["worker"]["combined"]}
    guard = api["api_inventory"]
    registry = load("addresses")["results"]["commercial"]["all"]
    units = load("units")["all"]
    site = load("triage")
    maps = load("maps")["pin_validation"]["after"]["quality"]
    checks = {k: maps[k]["sql"]["mapped"] for k in ("rent", "sale")}
    checks["inventory"] = checks["rent"] + checks["sale"]
    checks["pilot"] = maps["rent"]["sql"]["pilot_mapped"]
    for scope, rows in data.items():
        for row in rows:
            row["visible"] = count(checks.get(scope, 0))
            if row["visible"] > row["pins"] or (scope not in checks and row["pins"]):
                raise ValueError("unscored point or inconsistent saved/visible counts")
    if data["inventory"][0]["pins"] - checks["inventory"] != site["reasons"]["portal_pin_conflict"]:
        raise ValueError("unreconciled portal points")
    pages = recalculated["combined"]["attempted"]["outcomes"]
    attempts = sum(pages.values())
    if data["matched"][0]["n"] != pages["matched"] or api["all"]["matches"] != pages["matched"]:
        raise ValueError("worker disagrees with claims")
    words = {
        **scan_controls(load("membership")),
        **challenge_controls(load("regressions")),
        "ATTEMPTS": display(attempts), "MATCHED": display(pages["matched"]),
        "REFUSED": display(attempts - pages["matched"]), "TOTAL": display(data["inventory"][0]["n"]),
        "SHOP": display(data["pilot"][0]["n"]), "POINTS": display(data["pilot"][0]["pins"]),
        "OLD_STREETS": display(guard["old_url"]), "NEW_STREETS": display(guard["with_direct"]),
        "ORIGINAL_LINKS": display(api["api_shops"]["before"] // 2),
        "LINKS": display(api["api_shops"]["after"] // 2),
        "REGISTER_OK": display(registry["cli"]["agree"]),
        "REGISTER_WRONG": display(registry["cli"]["disagree"]),
        "PROBES": display(units["population"]["probes"]),
        "WRONG_UNITS": display(units["missing_true/rounded_buffer"]["wrong"]),
        "CASES": display(site["review_ad_count"]), "LEADS": display(site["review_pairs"]),
        "ENTRANCES": display(site["pilot_reasons"]["ask_for_entrance"]),
        "FLOOR_CONFLICTS": display(site["pilot_reasons"]["floor_conflict"]),
        "VAT_CONFLICTS": display(site["pilot_reasons"]["vat_conflict"]),
        "DATA": json.dumps(data, separators=(",", ":"), allow_nan=False),
        "SCOPES": "".join(f'<button type="button" value="{key}" aria-pressed="false" '
                          f'data-caption="{escape(note)}">{escape(name)}</button>' for key, name, note in SCOPES),
        "STEPS": "".join(f'<option value="{i}" data-caption="{escape(note)}">'
                         f'{i + 1} · {escape(name)}</option>' for i, (name, note) in enumerate(STEPS)),
    }
    template = (HERE / "explorer.html.in").read_text(encoding="utf-8")
    if len(STEPS) != len(STAGES):
        raise ValueError("describe each new stage")
    for marker, value in words.items():
        template = template.replace("@@" + marker + "@@", value)
    if "@@" in template:
        raise ValueError("unfilled template")
    return template


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--results", type=Path, default=HERE / "results")
    cli.add_argument("--controls", action="store_true", help="print the before/after assertion scores as JSON")
    args = cli.parse_args()
    if args.controls:
        report = json.loads((args.results / "regressions.json").read_text())
        print(json.dumps(compare_challenges(report), indent=2, allow_nan=False))
    else:
        print(build(args.results))
