"""Private ledgers in, anonymous sufficient counts out. Offline by default."""
import argparse
from collections import Counter
from datetime import datetime, timedelta
from pathlib import Path
import re

from address import evaluate, road_slug
from cohorts import assignment, date_streets, digest, final_validation, follow_up, key, panels, read, shop, validation
from geography import summary as map_check
from history import health, timeline
from identity import benchmark as hidden_ids
from links import benchmark as link_check, temporal
from metrics import BINARY, VAT, compress, compute, fields, render
from streets import benchmark as street_support

STATUSES = {"structured", "text", "conflict", "absent", "unparsed", "ambiguous"}
LEGACY = re.compile(
    r"https://www\.imot\.bg/obiava-2[a-z]([0-9]{15})-dava-pod-naem-magazin-grad-sofiya-"
    r"([a-z0-9]+(?:-[a-z0-9]+)*)-(ul|bul|pl)-([a-z]+(?:-[a-z]+)*)")


def legacy(r):
    """Literal d9bda14 shop expression, also checked independently in PostgreSQL."""
    if r["source"] != "imot" or r["missing"] or r["pin"] or r["kind"] != "Shop":
        return None
    m = LEGACY.fullmatch(r["url"])
    if (m and m[1] == r["id"] and 2 <= len(m[4]) <= 65
            and not re.search(r"(^|-)(ul|bul|pl|bl)(-|$)", m[2])
            and not re.search(r"(^|-)(ul|bul|pl|bl|nomer|do|sreshtu)(-|$)", m[4])):
        return m[3] + " " + m[4].replace("-", " ")
    return None


def clue(r):
    v = r["clue"]
    return v["kind"] + " " + v["name"] if v else None


def baseline(rows, roads):
    labels = [v for r in rows if (v := clue(r))]
    floor = sum(r["floor"] is not None for r in rows)
    terms = sum(r["vat"] in BINARY for r in rows)
    n = len(rows)
    return {
        "n": n, "cohort_sha256": digest(rows),
        "price": sum(bool(r["price"]) for r in rows), "area": sum(bool(r["area"]) for r in rows),
        "variable_terms": sum(r["price_from"] or bool(r["max_area"]) for r in rows),
        "missing": sum(bool(r["missing"]) for r in rows),
        "last_seen": max((r["last_seen"] for r in rows), default=None),
        "pins": sum(r["pin"] for r in rows),
        "approximate": sum(r["pin"] and r["quality"] == "approximate" for r in rows),
        "geography": Counter(r["geo_source"] or "none" for r in rows),
        "has_address": sum(r["has_address"] for r in rows), "district": sum(bool(r["district"]) for r in rows),
        "grouped": sum(r["grouped"] for r in rows), "reposts": sum(r["reposts"] or 0 for r in rows),
        "floor": floor, "ground": sum(r["floor"] == 0 for r in rows),
        "known_vat": terms, "unknown_vat": n - terms,
        "all_three": sum(r["pin"] and r["floor"] is not None and r["vat"] in BINARY for r in rows),
        "evidence": Counter(r["location_category"] or "no_record" for r in rows),
        "old_street": sum(bool(legacy(r)) for r in rows),
        "lost_street": sum(bool(legacy(r)) and legacy(r) != clue(r) for r in rows),
        "letters": sum(not re.search("[0-9]", s) for s in labels), "with_dates": len(labels),
        "unique_road": sum(len(roads.get(s, ())) == 1 for s in labels),
        "ambiguous_road": sum(len(roads.get(s, ())) > 1 for s in labels),
        "dictionary_miss": sum(s not in roads for s in labels),
    }


def inventory(rows, roads):
    return {"panels": {s: baseline(group, roads) for s, group in panels(rows).items()},
            "sources": {s: baseline([r for r in rows if r["source"] == s], roads)
                        for s in sorted({r["source"] for r in rows})},
            "source_pilot": {s: baseline([r for r in rows if r["source"] == s and shop(r)], roads)
                             for s in sorted({r["source"] for r in rows if shop(r)})},
            "kind": {s: baseline([r for r in rows if r["kind"] == s], roads)
                     for s in sorted({r["kind"] for r in rows})}}


def check_field(record, field):
    status = record.get("status")
    if (set(record) - {"status", "value"} or status not in STATUSES
            or (status in ("structured", "text")) != ("value" in record)):
        raise ValueError("invalid status or missing value")
    if "value" in record:
        v = record["value"]
        if field == "floor" and (type(v) is not int or not -99 <= v <= 99):
            raise ValueError("invalid floor")
        if field == "vat" and v not in VAT:
            raise ValueError("invalid treatment")


def bind(rows, ledger, *, dates=False, require_panel=False, validation_cards=None, groups=None):
    """Fail on substitutions, duplicates, changed observations, stale checks or scope."""
    expected = groups if groups is not None else (date_streets(rows) if dates else assignment(rows))
    if validation_cards is not None:
        expected = validation(rows, validation_cards)
    selected = [(g, r) for g, items in expected.items() for r in items]
    records = {key(x): x for x in ledger}
    if (not selected or len(selected) != len(records) or len(ledger) != len(records)
            or set(records) != {key(r) for _, r in selected}):
        raise ValueError("cohort mismatch")
    for group, r in selected:
        a = records[key(r)]
        if a["result"] not in ("matched", "unavailable", "different_url", "different_terms", "different_area",
                               "different_type_or_district", "unbound"):
            raise ValueError("unrecognised outcome")
        age = datetime.fromisoformat(a["checked_at"]) - datetime.fromisoformat(r["last_seen"])
        if (group != a["group"] or r["obs_id"] != a["obs_id"] or r["missing"]
                or not timedelta(0) <= age <= timedelta(days=7)):
            raise ValueError("unmatched or stale observation")
        if a["result"] == "matched":
            if (a["rule"] != "imot-commercial-v1" or r["source"] not in ("imot", "imot_sale")
                    or (r["market"] == "rent") != (r["source"] == "imot")
                    or r["currency"] != "EUR" or r["price_from"]
                    or r["max_area"] or not r["price"] or not r["area"] or r["transaction"] != r["market"]
                    or r["period"] != ("month" if r["market"] == "rent" else "total")):
                raise ValueError("invalid matched detail")
            for f in ("floor", "vat"):
                check_field(a[f], f)
                if require_panel:
                    check_field(a["panel"][f], f)
        elif any(k in a for k in ("floor", "vat", "panel", "cues", "header", "attributes")):
            raise ValueError("attempted use of unmatched detail")
    return records


def anonymize(r, roads, a=None, first=None):
    """Keep enough information to score agreement. Never emit a street or source ID.

    Street references use an arbitrary equality indicator instead of names.
    Missing labels remain None even if the classifier made a prediction.
    """
    a, first = a or {}, first or {}
    old, name = legacy(r), clue(r)
    ref = a.get("ref", {}) if a.get("result") == "matched" else {}
    label = road_slug(ref["street"]) if ref.get("street") else None
    def equal(prediction):
        return None if prediction is None else int(bool(label) and label == prediction)
    case = dict(group=a.get("group", "pilot"), outcome=a.get("result", "missed_scan" if r["missing"] else "other_source"),
                first_matched=first.get("result") == "matched", floor=r["floor"],
                vat=r["vat"] if r["vat"] in BINARY else None, pin=r["pin"],
                old_road=equal(old), road=equal(name), road_ref=1 if label else None,
                date=bool(name and re.search(r"\d", name)), unique_road=len(roads.get(name, ())) == 1,
                location=a.get("page_location"))
    for f in ("floor", "vat"):
        case[f + "_ref"] = ref.get(f)
        case[f + "_panel"] = a.get("panel", {}).get(f, {}).get("value")
        case[f + "_status"] = a.get(f, {}).get("status")
        case[f + "_result"] = a.get(f, {}).get("value")
        case["first_" + f] = first.get(f, {}).get("value")
    return case


def card_table(ads, cards):
    table = []
    for c in cards:
        r = ads[key(c)]
        if (r["obs_id"] != c["obs_id"] or r["floor"] != c["saved"]
                or r["vat"] != c["saved_vat"] or r["missing"]):
            raise ValueError("unbound catalogue observation")
        checked = c["detail"] == "matched" if "detail" in c else False
        ref = c["ref"] if checked else {}
        table.append(dict(detail=c.get("detail", "not_selected"), saved=r["floor"], before=c["before"],
                          after=c["after"], ref=ref.get("floor"), ref_vat=ref.get("vat"),
                          vat=c["card_vat"] if c["card_vat"] in BINARY else None))
    return compress(table)


def separate_cards(rows, cards, combined):
    """Audit the independent card checks outside the full worker sample.

    The cards lack the complete worker payload and the exact detail fetch
    time. Never use them in projections, continuity or the primary count.
    """
    ads = {key(r): r for r in rows}
    table = []
    for c in cards:
        identity = key(c)
        if c.get("detail") != "matched" or identity in combined:
            continue
        r = ads[identity]
        age = datetime.fromisoformat(c["checked_at"]) - datetime.fromisoformat(r["last_seen"])
        if (r["obs_id"] != c["obs_id"] or r["missing"] or r["floor"] != c["saved"]
                or r["vat"] != c["saved_vat"] or not timedelta(0) <= age <= timedelta(days=7)):
            raise ValueError("unbound separate catalogue check")
        cell = dict(market=r["market"], floor=r["floor"], vat=r["vat"] if r["vat"] in BINARY else None,
                    outcome="matched", pin=r["pin"])
        for field in ("floor", "vat"):
            note = c["checked_" + field]
            check_field(note, field)
            cell[field + "_status"] = note["status"]
            cell[field + "_result"] = note.get("value")
            cell[field + "_ref"] = c["ref"].get(field)
            cell[field + "_panel"] = None
        table.append(cell)
    return compress(table) if table else None


def opportunities(records):
    accepted = [a for a in records if a["result"] == "matched"]
    return {
        "matched": len(accepted),
        "broad_mentions": Counter(k for a in accepted for k in a["ref"].get("mentions", [])),
        "specific_review": Counter(k for a in accepted for k, v in a["cues"].items() if v["status"] == "review"),
        "ambiguous": Counter(k for a in accepted for k, v in a["cues"].items() if v["status"] == "ambiguous"),
        "body_mentions_no_floor_label": sum(a["ref"].get("floor_mention", False)
                                            and a["ref"].get("floor") is None for a in accepted),
        "body_id": sum(a["ref"].get("id_mention", False) for a in accepted),
        "body_number_marker": sum(a["ref"].get("address_marker", False) for a in accepted),
        "other_location": sum(a["ref"].get("other_location", False) for a in accepted),
    }


def study(rows, roads, reference, first, dated, cards, holdout=None):
    ads = {key(r): r for r in rows}
    previous, final = bind(rows, first), bind(rows, reference, require_panel=True)
    dates = bind(rows, dated, dates=True, require_panel=True)
    if set(final) & dates.keys():
        raise ValueError("date comparison overlaps primary sample")
    combined = final | dates
    main = [anonymize(r, roads, combined.get(key(r)), previous.get(key(r))) for r in rows
            if key(r) in combined or shop(r)]
    tables = {"details": compress(main), "cards": card_table(ads, cards)}
    overlays = {}
    for stage in ("saved", "panel_floor", "panel_binary", "panel_treatment",
                  "conflict_guard", "with_text", "screened"):
        # Report only the tested main sample's contribution to the census.
        # Neither an extrapolation nor a write back to historical observations.
        picked = [fields(anonymize(r, roads, final.get(key(r))), stage) for r in rows]
        overlays[stage] = {"n": len(picked), "floor": sum(f is not None for f, v in picked),
                           "binary_vat": sum(v in BINARY for f, v in picked),
                           "treatments": sum(v in VAT for f, v in picked), "pins": sum(r["pin"] for r in rows)}
    status = Counter((previous[k]["result"], final[k]["result"]) for k in final)
    summary = {
        "main_sha256": digest(reference), "dates_sha256": digest(dated), "cards_sha256": digest(cards),
        "cards_overlap_main": len(set(map(key, cards)) & final.keys()),
        "matched_sha256": digest([r for r in reference if r["result"] == "matched"]),
        "first_vs_final": {left + " -> " + right: n for (left, right), n in status.items()},
        "census_main_overlay": overlays,
        "opportunities": opportunities(reference), "pilot_opportunities": opportunities(
            [a for a in reference if a["group"] == "pilot"]),
    }
    if holdout is not None:
        unseen = bind(rows, holdout, require_panel=True, validation_cards=cards)
        challenges = [r for r in holdout if r["group"] == "numbered_streets"]
        tested = [r for r in holdout if r["group"] != "numbered_streets"]
        if set(map(key, tested)) & (combined.keys() | set(map(key, cards))):
            raise ValueError("unseen control sample leaked into development")
        summary.update(validation_sha256=digest(tested), numbered_sha256=digest(challenges),
                       numbered_overlap_main=len(set(map(key, challenges)) & final.keys()),
                       validation_opportunities=opportunities(tested))
        tables["validation"] = compress([anonymize(ads[k], roads, a) for k, a in unseen.items()])
    return tables, summary


def save(directory, name, data):
    (directory / (name + ".json")).write_text(render(data), encoding="utf-8")


def latest_checks(rows, directory):
    """Keep the most recent attempt per source and ID, even on failure."""
    checks = {}
    for stem, groups in (
        ("confirmed", assignment(rows)),
        ("dates", date_streets(rows)),
        ("validation", validation(rows, read(directory / "card-check.jsonl"))),
        ("follow-up", follow_up(rows, directory)),
    ):
        records = bind(rows, read(directory / (stem + ".jsonl")), groups=groups, require_panel=True)
        for k, item in records.items():
            if k in checks and datetime.fromisoformat(item["checked_at"]) <= datetime.fromisoformat(checks[k]["checked_at"]):
                raise ValueError("ambiguous check order")
            checks[k] = item
    return checks


def latest_table(rows, roads, checks, *, by_market=False):
    cases = []
    for ad in rows:
        item = checks.get(key(ad))
        record = anonymize(ad, roads, item)
        record["group"] = "pilot" if shop(ad) else "outside_pilot"
        if by_market:
            record["market"] = ad["market"]
        if not item:
            record["outcome"] = "not_checked"
        cases.append(record)
    return compress(cases)


def paired_final(rows, roads, directory, previous):
    """Same response, three reader revisions. Keep this sample independent."""
    groups = final_validation(rows, directory)
    latest = bind(rows, read(directory / "final.jsonl"), groups=groups, require_panel=True)
    if latest.keys() & previous.keys():
        raise ValueError("final check overlaps main sample")
    ads = {key(r): r for r in rows}
    tables, changes = {}, {}
    for rev in ("886fbd3", "499aa4b", "3d2d754"):
        coded = []
        for item in latest.values():
            if rev == "3d2d754" or item["result"] in ("unavailable", "different_url"):
                coded.append(item)
            else:
                context = {k: item[k] for k in ("source", "id", "obs_id", "checked_at", "group", "ref")}
                coded.append(context | item["frozen"][rev])
        before = bind(rows, coded, groups=groups, require_panel=True)
        changes[rev] = {field: sum(row.get(field) != latest[k].get(field) for k, row in before.items())
                        for field in ("result", "floor", "vat", "panel", "header", "page_location")}
        tables[rev] = compress([anonymize(ads[k], roads, item) for k, item in before.items()])
    return tables, {"sample_sha256": digest(latest.values()), "changes_from_last": changes,
                    "outcomes": {g: Counter(latest[key(r)]["result"] for r in group) for g, group in groups.items()}}


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("snapshot", type=Path)
    cli.add_argument("references", type=Path)
    cli.add_argument("out", type=Path)
    cli.add_argument("--prior", type=Path)
    cli.add_argument("--early", type=Path)
    cli.add_argument("--origin", type=Path)
    cli.add_argument("--mirror", type=Path)
    cli.add_argument("--ledgers", type=Path)
    cli.add_argument("--osm", type=Path)
    cli.add_argument("--places", type=Path)
    cli.add_argument("--archive", type=Path)
    cli.add_argument("--health", type=Path)
    cli.add_argument("--timeline", type=Path)
    args = cli.parse_args()
    args.out.mkdir(exist_ok=True, parents=True)
    rows = read(args.snapshot)
    references, roads = evaluate(args.references, args.osm, args.places)
    save(args.out, "addresses", references)
    snapshots = {"latest": rows}
    for name in ("early", "prior"):
        if path := getattr(args, name):
            snapshots[name] = read(path)
    save(args.out, "inventory", {k: inventory(v, roads) for k, v in snapshots.items()})
    if args.origin or args.mirror:
        if not (args.origin and args.mirror):
            cli.error("--origin and --mirror must be paired")
        seed = read(args.origin)
        if seed != read(args.mirror):
            raise ValueError("the two early copies are not identical inventories")
        save(args.out, "origin", {"inventory": inventory(seed, roads), "mirror_identical": True,
                                   "against_latest": temporal(seed, rows)})
    if args.osm:
        save(args.out, "geography", map_check(args.osm, rows))
        save(args.out, "streets", street_support(args.osm, args.references, snapshots))
    details, combined_checks = {}, None
    if args.ledgers:
        validation_path = args.ledgers / "validation.jsonl"
        tables, study_data = study(rows, roads, *(read(args.ledgers / (name + ".jsonl"))
                                               for name in ("confirmed", "pages", "dates", "card-check")),
                                    holdout=read(validation_path) if validation_path.exists() else None)
        details = bind(rows, read(args.ledgers / "confirmed.jsonl"), require_panel=True)
        if (args.ledgers / "follow-up.jsonl").exists():
            details = latest_checks(rows, args.ledgers)
            tables["latest"] = latest_table(rows, roads, details)
            study_data["latest_opportunities"] = opportunities(list(details.values()))
            study_data["attempted_sha256"] = digest(details.values())
            if (args.ledgers / "final.jsonl").exists():
                tables["paired"], study_data["paired"] = paired_final(rows, roads, args.ledgers, details)
            if args.archive and (args.ledgers / "new-sales.jsonl").exists():
                from combined import checked
                combined_checks = checked(rows, args.ledgers, args.archive)
                tables["combined"] = latest_table(rows, roads, combined_checks, by_market=True)
                separate = separate_cards(rows, read(args.ledgers / "card-check.jsonl"), combined_checks)
                if separate:
                    tables["separate_cards"] = separate
                study_data["combined_opportunities"] = opportunities(list(combined_checks.values()))
                study_data["combined_sha256"] = digest(combined_checks.values())
                study_data["measured_attributes"] = Counter(
                    k for item in combined_checks.values() if item["result"] == "matched" for k in item.get("attributes", {}))
                save(args.out, "combined_links", link_check(
                    [snapshots[k] for k in ("prior", "early") if k in snapshots], rows, combined_checks))
        save(args.out, "observations", tables)
        save(args.out, "outcomes", compute(tables))
        save(args.out, "study", study_data)
    save(args.out, "links", link_check([snapshots[k] for k in ("prior", "early") if k in snapshots], rows, details))
    if len(snapshots) > 1:
        save(args.out, "hidden_ids", {k: hidden_ids(v, rows) for k, v in snapshots.items() if k != "latest"})
    if args.health:
        totals, complete = health(args.health)
        save(args.out, "health", totals)
        if args.timeline:
            save(args.out, "timeline", timeline(args.timeline, complete, rows, combined_checks or details))
