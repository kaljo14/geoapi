"""Prepare or score private, prediction-free forms against a verified replay.

This is a research comparison, with no network client or write path to the app.
Blank rows remain unknown. Both the selected and the withheld pairs are scored.
"""
import argparse
import csv
from datetime import date, datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re

from check import HERE, differences, references
from cohorts import key, read, shop
from links import pairs
from metrics import VAT, fields, ratio, render, score
from study import anonymize, clue, legacy

FORM = {"offers": ("floor", "vat", "road_type"), "pins": ("same_building",), "pairs": ("same_unit",)}
META = ("case", "same_observation", "basis", "verified_on")
BASIS = {"premises_check", "signed_terms", "owner_confirmation", "official_record"}
YES_NO = {"yes", "no"}


def identity(r):
    return {f: r[f] for f in ("source", "id", "obs_id", "last_seen")}


def token(kind, rows):
    content = json.dumps([kind, *map(identity, rows)], sort_keys=True)
    return "Q" + hashlib.sha256(("sofia-v1/" + content).encode()).hexdigest()[:20]


def frame(rows, checked, queue):
    """Include all triage and tested offers, and 50 other controls per market."""
    cases = {kind: {} for kind in FORM}

    def add(kind, group, predictions):
        code = token(kind, group)
        if code in cases[kind]:
            raise ValueError("duplicate observation or pair")
        cases[kind][code] = (list(map(identity, group)), predictions)

    flags = {key(r): r["reasons"] for r in queue}
    focus = set(flags) | set(checked)
    controls = set()
    for market in ("rent", "sale"):
        other = [r for r in rows if key(r) not in focus and r["market"] == market]
        controls.update(key(r) for r in sorted(other, key=lambda r: token("control", [r]))[:50])
    for r in rows:
        k = key(r)
        if r["pin"]:
            add("pins", [r], {"saved": True, "screened": "portal_pin_conflict" not in flags[k]})
        if k not in focus and k not in controls:
            continue
        item = anonymize(r, {}, checked.get(k))
        estimates = {"pilot": shop(r), "control": k in controls}
        for stage, road in (("saved", legacy(r)), ("undisputed_structured", clue(r))):
            estimates[stage] = (*fields(item, stage), road.split()[0] if road else None)
        add("offers", [r], estimates)
    comparisons = []
    pairs(rows, supplements=checked, comparisons=comparisons)
    for group, decisions in comparisons:
        add("pairs", group, decisions)
    return cases


def template(directory, cases):
    directory.mkdir(mode=0o700)
    with (directory / "lookup.jsonl").open("x", encoding="utf-8") as lookup:
        for kind, group in cases.items():
            with (directory / (kind + ".csv")).open("x", newline="", encoding="utf-8") as out:
                writer = csv.writer(out)
                writer.writerow(META + FORM[kind])
                for code, (observations, _) in sorted(group.items()):
                    writer.writerow([code] + [""] * (len(META) - 1 + len(FORM[kind])))
                    print(json.dumps(dict(case=code, form=kind, observations=observations)), file=lookup)


def parse(field, raw):
    if not raw:
        return None
    if field == "floor" and re.fullmatch("0|-?[1-9][0-9]?", raw):
        return int(raw)
    if (field == "vat" and raw in VAT) or (field == "road_type" and raw in {"ul", "bul", "pl"}):
        return raw
    if field in ("same_unit", "same_building") and raw in YES_NO:
        return raw == "yes"
    raise ValueError("invalid " + field)


def labels(handle, kind, cases):
    reader = csv.reader(handle, strict=True)
    columns = META + FORM[kind]
    if next(reader, []) != list(columns):
        raise ValueError("unexpected columns in " + kind)
    result = {}
    for row in reader:
        if len(row) != len(columns) or row[0] not in cases or row[0] in result:
            raise ValueError("unexpected, repeated or malformed case")
        code, same, basis, stamp, *values = row
        if any(row[1:]):
            if same != "yes" or basis not in BASIS or not any(values):
                raise ValueError("need a verified outcome for the same observation")
            oldest = max(datetime.fromisoformat(r["last_seen"]).astimezone(timezone.utc).date()
                         for r in cases[code][0])
            if not (oldest.isoformat() <= stamp <= datetime.now(timezone.utc).date().isoformat()
                    and date.fromisoformat(stamp).isoformat() == stamp):
                raise ValueError("verification outside observation window")
        result[code] = tuple(parse(k, v) for k, v in zip(FORM[kind], values, strict=True))
    if result.keys() != cases.keys():
        raise ValueError("missing cases in " + kind)
    return result


def binary(readings):
    """A rejected lead could be a real match. Never treat blank as negative."""
    cells = {k: 0 for k in ("tp", "fp", "tn", "fn", "unlabelled_selected", "unlabelled_withheld")}
    for selected, label in readings:
        if label is None:
            cells["unlabelled_selected" if selected else "unlabelled_withheld"] += 1
        else:
            cells[("tp" if selected else "fn") if label else ("fp" if selected else "tn")] += 1
    tp, fp, tn, fn = (cells[k] for k in ("tp", "fp", "tn", "fn"))
    return dict(cells, precision=ratio(tp, tp + fp), recall=ratio(tp, tp + fn),
                false_positive_rate=ratio(fp, fp + tn), accuracy=ratio(tp + tn, tp + tn + fp + fn))


def summarize(cases, directory):
    lookup = directory / "lookup.jsonl"
    expected = [dict(case=code, form=kind, observations=refs)
                for kind, group in cases.items() for code, (refs, _) in sorted(group.items())]
    if (lookup.is_symlink() or not lookup.is_file()
            or list(map(json.loads, lookup.read_text(encoding="utf-8").splitlines())) != expected):
        raise ValueError("lookup differs from frozen observations")
    result = {}
    for kind, group in cases.items():
        path = directory / (kind + ".csv")
        if path.is_symlink() or not path.is_file():
            raise ValueError("missing or linked label file")
        with path.open(newline="", encoding="utf-8-sig") as file:
            answers = labels(file, kind, group)
        if kind == "offers":
            for cohort in ("all", "pilot", "control"):
                sample = [(row, answers[k]) for k, (_, row) in group.items() if cohort == "all" or row[cohort]]
                result[cohort] = {stage: {
                    name: score((r[stage][i], a[i]) for r, a in sample)
                    for i, name in enumerate(FORM[kind])} for stage in ("saved", "undisputed_structured")}
        elif group:
            result[kind] = {rule: binary((r[rule], answers[k][0]) for k, (_, r) in group.items())
                            for rule in next(iter(group.values()))[1]}
    return result


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("action", choices=("prepare", "score"))
    cli.add_argument("run", type=Path)
    cli.add_argument("directory", type=Path)
    cli.add_argument("--archive", required=True, type=Path)
    args = cli.parse_args()
    os.umask(0o077)
    private = args.directory if args.action == "score" else args.directory.parent
    if (args.directory.resolve().is_relative_to(HERE.parent) or private.is_symlink()
            or private.stat().st_mode & 0o077 or args.run.stat().st_mode & 0o077):
        cli.error("use private directories with mode 0700 outside the repository")
    manifest = (HERE / "inputs/references.sha256").read_text().splitlines()
    if any(differences(args.run)) or not set(references({"ARCHIVE": args.archive})).issubset(manifest):
        cli.error("replay or archive differs from the frozen evaluation")
    from combined import checked
    data = read(args.run / "quality.v2.jsonl")
    cases = frame(data, checked(data, args.run / "checks", args.archive), read(args.run / "triage.jsonl"))
    if args.action == "prepare":
        template(args.directory, cases)
        print(render({k: len(v) for k, v in cases.items()}), end="")
    else:
        print(render(summarize(cases, args.directory)), end="")
