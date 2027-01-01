"""Prepare private, non-actioning verification queues from a historical run."""
import argparse
from collections import Counter
import json
import os
from pathlib import Path

from address import street
from cohorts import key, read, shop
from geography import Roads
from links import pairs, stable
from metrics import BINARY, render
from roadcheck import Evidence
from study import latest_checks
from streets import Directory

SITE = {"building": "verify_building", "conflict": "location_conflict", "address": "verify_address",
        "point": "verify_point"}


def field_state(ad, item, field):
    seen = ad[field] is not None if field == "floor" else ad[field] in BINARY
    if item.get("result") != "matched":
        return "saved" if seen else "unchecked"
    checked = item[field]
    if checked["status"] == "conflict" or (seen and "value" in checked and ad[field] != checked["value"]):
        return "conflict"
    if seen:
        return "saved"
    if field == "floor" and checked["status"] == "absent" and item["ref"].get("floor_mention"):
        return "body_mention"
    return checked["status"]


def registry_flag(ad, check):
    """Check only the road, independently of the SQL location veto."""
    if ad.get("location_category") != "building" or check.get("result") != "matched":
        return None
    header = check.get("header")
    if not header:
        return "building_no_heading"
    claim = street(header, titles=True)
    registered = street(ad.get("registry_road") or "", titles=True)
    if not registered or not claim:
        return "building_road_unresolved"
    if registered[1] != claim[1]:
        return "building_road_name_conflict"
    if registered[0] != claim[0]:
        return "building_road_type_conflict"
    return None


def review(rows, history, checked, roads, directory=None, readings=None, pin_issues=frozenset(), road_types=None):
    previous = [{key(r): r for r in past} for past in history]
    for r in rows:
        item = checked.get(key(r), {})
        if item and (item["obs_id"] != r["obs_id"] or key(item) != key(r)):
            raise ValueError("unmatched detail")
        flags = set()
        if readings and key(r) in readings:
            flags.add(readings[key(r)])
        if item and item["result"] != "matched":
            flags.add("recheck_source")
        if r["pin"]:
            flags.add("confirm_pin_precision")
            if key(r) in pin_issues:
                flags.add("portal_pin_conflict")
        if shop(r) and not r["pin"]:
            flags.add("ask_for_entrance")
        for label in (r["location_category"], item.get("page_location")):
            if label in SITE:
                flags.add(SITE[label])
        if flag := registry_flag(r, item):
            flags.add(flag)
        if road_types and (flag := road_types.flag(r)):
            flags.add(flag)
        if roads and r["clue"]:
            test = roads.check(r)
            if directory:
                _, state, distance = directory.evidence(r, roads)
                if state == "map_disagreement":
                    flags.add("street_boundary_" + (str(distance) + "m" if distance else "distant_or_missing"))
                if state in ("collision", "abbreviation_review", "registry_only"):
                    flags.add("street_" + state)
            elif test in ("transliteration_collision", "district_disagreement", "outside_mapped_areas"):
                flags.add("street_" + test)
        states = {field: field_state(r, item, field) for field in ("floor", "vat")}
        for field, state in states.items():
            if state not in ("saved", "structured") and (state != "unchecked" or shop(r)):
                flags.add(field + "_" + state)
            if state == "unchecked":
                for past in previous:
                    old = past.get(key(r))
                    if stable(old, r) and (old[field] is not None if field == "floor" else old[field] in BINARY):
                        flags.add(field + "_previous_only")
        for field in ("height_m", "usable_sqm", "window_m", "frontage_m", "power_kw",
                      "deposit_rents", "maintenance_eur_sqm_month", "lease_months", "street"):
            if item.get("cues", {}).get(field, {}).get("status") == "review":
                flags.add("inspect_" + field)
        if flags:
            yield dict(source=r["source"], id=r["id"], observation_id=r["obs_id"], last_seen=r["last_seen"],
                       checked_at=item.get("checked_at"), result=item.get("result", "not_checked"),
                       pilot=shop(r), fields=states, reasons=sorted(flags), action="manual_review")


def write(directory, name, records):
    with (directory / (name + ".jsonl")).open("x", encoding="utf-8") as file:
        for r in records:
            print(json.dumps(r, ensure_ascii=False, sort_keys=True), file=file)


def queues(rows, history, checked, roads, destination, directory=None, readings=None, road_types=None):
    if (destination.resolve().is_relative_to(Path(__file__).resolve().parents[1])
            or destination.stat().st_mode & 0o077):
        raise ValueError("use a private directory outside the repository with mode 0700")
    import api
    decisions = api.decisions(rows, api.expressions(api.points(rows)))
    pin_issues = {k for k, why in decisions.items() if why}
    queue = sorted(review(rows, history, checked, roads, directory, readings, pin_issues, road_types), key=lambda r: (
        not any("conflict" in f or f in SITE.values() for f in r["reasons"]),
        not r["pilot"], "inspect_floor_subject" not in r["reasons"], "inspect_floor_context" not in r["reasons"], key(r)))
    _, leads = pairs(rows, supplements=checked, histories=history)
    held = 0
    for pair in leads:
        if any(key(obs) in pin_issues for obs in pair["observations"]):
            held += 1
            pair["action"] = "resolve_pin_conflict_first"
            for obs in pair["observations"]:
                if key(obs) in pin_issues:
                    obs["portal_pin_conflict"] = True
    write(destination, "triage", queue)
    write(destination, "links-review", leads)
    return {
        "review_ad_count": len(queue), "review_pairs": len(leads), "pairs_with_hidden_pin": held,
        "reasons": Counter(f for r in queue for f in r["reasons"]),
        "pilot_reasons": Counter(f for r in queue if r["pilot"] for f in r["reasons"]),
        "pilot_states": {f: Counter(field_state(r, checked.get(key(r), {}), f) for r in rows if shop(r))
                         for f in ("floor", "vat")},
    }


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("run", type=Path, help="private output of replay.sh")
    cli.add_argument("--ledgers", type=Path)
    cli.add_argument("--osm", type=Path)
    cli.add_argument("--archive", type=Path)
    args = cli.parse_args()
    os.umask(0o077)
    rows = read(args.run / "quality.v2.jsonl")
    history = [read(p) for p in (args.run / "prior.v2.jsonl", args.run / "early.v2.jsonl") if p.exists()]
    path = args.osm or args.run / "geo-osm.jsonl"
    checks = latest_checks(rows, args.ledgers) if args.ledgers else {}
    if args.archive and args.ledgers:
        from combined import checked
        checks = checked(rows, args.ledgers, args.archive)
    readings = {}
    if args.archive and args.ledgers and (args.ledgers / "narrative.jsonl").exists():
        from narrative import cohort, flags
        readings = flags(cohort(rows, checks), checks, read(args.ledgers / "narrative.jsonl"))
    extra = args.run / "road-types.jsonl"
    print(render(queues(rows, history, checks, Roads(path) if path.exists() else None, args.run,
                        Directory.load(path) if path.exists() else None, readings,
                        Evidence.load(path, extra) if extra.exists() else None)), end="")
