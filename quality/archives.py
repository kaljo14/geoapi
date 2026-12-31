"""Use the optional private lonctus.history.v1 shop archive as older evidence.

Drop GeoPulse copies, check the manifest, bind historical operation codes and
measure drift. Older claims can never become current terms, pins or links.
"""
import argparse
from collections import Counter, defaultdict
import csv
from datetime import datetime
from decimal import Decimal
import hashlib
import json
from pathlib import Path
import re
import sys

from cohorts import digest, key, read, shop
from metrics import BINARY, render, score
from study import bind, latest_checks


def release(root):
    import pyarrow.parquet as pq

    manifest = json.loads((root / "manifest.json").read_text())
    if manifest["contract"] != "lonctus.history.v1" or manifest["usage"] != "private research":
        raise ValueError("unexpected historical release")

    def verified(table, columns):
        source = root / (table + ".parquet")
        digest = hashlib.sha256(source.read_bytes()).hexdigest()
        spec = manifest["tables"][table]
        if digest != spec["sha256"]:
            raise ValueError("historical table hash mismatch")
        data = pq.read_table(source, columns=columns.split())
        if data.num_rows != spec["rows"]:
            raise ValueError("historical table size mismatch")
        return data.to_pylist()

    captures = verified("archive_captures", "capture_id provider portal captured_at status")
    originals = {c["capture_id"]: c for c in captures}
    if len(captures) != len(originals):
        raise ValueError("repeated capture")
    full = verified("historical_listing_observations",
                    "capture_id external_id market portal floor vat street_hint latitude longitude eligible "
                    "building_year period area district_raw currency price_eur listing_url")
    result = []
    for r in full:
        c = originals[r["capture_id"]]
        if c["provider"] == "geopulse":
            continue
        if c["provider"] not in ("cc", "wayback") or c["status"] != "parsed" or c["portal"] != r["portal"]:
            raise ValueError("unknown archive source")
        result.append(dict(r, observed=c["captured_at"], provider=c["provider"]))
    return result, len(full) - len(result)


def identity(r):
    ad = r["external_id"]
    if r["market"] not in ("rent", "sale"):
        raise ValueError("unknown market")
    if r["portal"] == "imot":
        prefix = "2m" if r["market"] == "rent" else "1l"
        if (not re.fullmatch(prefix + r"[0-9]{5,18}", ad)
                or not re.search(r"(?:obiava-|[?&]adv=)" + ad + r"(?:-|&|$)", r["listing_url"])):
            raise ValueError("unbound archived Imot shop")
        ad = ad[2:]
    return r["portal"] + ("_sale" if r["market"] == "sale" else ""), ad


def same_terms(old, ad):
    return (identity(old) == key(ad) and not ad["missing"] and ad["kind"] == "Shop"
            and old["eligible"] and old["market"] == ad["market"] == ad["transaction"]
            and old["period"] == ad["period"] == ("month" if ad["market"] == "rent" else "total")
            and old["currency"] == ad["currency"] == "EUR" and ad["price"] and ad["area"]
            and old["listing_url"] == ad["url"] and old["district_raw"] == ad["district"]
            and not ad["max_area"] and not ad["price_from"] and old["area"] == Decimal(ad["area"])
            and old["price_eur"] == Decimal(ad["price"]) and old["observed"] < datetime.fromisoformat(ad["last_seen"]))


def selection(history, rows, directory):
    """Unseen, stable Imot shops. No selection by floor, VAT or page outcome."""
    excluded = {key(r) for stem in ("confirmed", "dates", "validation", "cards", "card-check", "identity",
                                     "final", "follow-up") for r in read(directory / (stem + ".jsonl"))}
    by_id = defaultdict(list)
    for r in history:
        if r["portal"] == "imot":
            by_id[identity(r)].append(r)
    sample = []
    for ad in sorted(rows, key=key):
        if key(ad) in excluded or key(ad) not in by_id:
            continue
        older = sorted(by_id[key(ad)], key=lambda r: r["observed"])
        if len(older) > 1 and older[-1]["observed"] == older[-2]["observed"]:
            continue
        if same_terms(older[-1], ad):
            sample.append(ad)
    return {"archive_unseen": sample}


def coverage(rows):
    counts = Counter()
    for r in rows:
        counts["rows"] += 1
        counts["qualified"] += r["eligible"]
        counts["floor"] += r["floor"] is not None
        counts["ground"] += r["floor"] == 0
        counts["binary_vat"] += r["vat"] in BINARY
        counts["street"] += bool(r["street_hint"])
        counts["pin"] += r["latitude"] is not None and r["longitude"] is not None
        counts["year"] += r["building_year"] is not None
    counts["distinct_ids"] = len(set(map(identity, rows)))
    return counts


def compare(history, current, details):
    reference, score_rows = {}, []
    totals, drift = Counter(), Counter()
    for k, same_id in history.items():
        if k not in current:
            continue
        ad = current[k]
        same_id = sorted(same_id, key=lambda x: (x["observed"], x["capture_id"]))
        for field in ("district_raw", "area", "price_eur", "listing_url", "floor", "vat", "building_year"):
            drift["varies_" + field] += len({r[field] for r in same_id if r[field] not in (None, "unknown")}) > 1
        old = same_id[-1]
        totals["same_id"] += 1
        totals["different_url"] += old["listing_url"] != ad["url"]
        totals["different_price"] += old["price_eur"] != (Decimal(ad["price"]) if ad["price"] else None)
        totals["different_area"] += old["area"] != (Decimal(ad["area"]) if ad["area"] else None)
        totals["different_district"] += old["district_raw"] != ad["district"]
        totals["same_time_ambiguity"] += len(same_id) > 1 and same_id[-2]["observed"] == old["observed"]
        # Never choose an earlier version because it matches today's terms.
        if not same_terms(old, ad) or (len(same_id) > 1 and same_id[-2]["observed"] == old["observed"]):
            continue
        totals["same_terms"] += 1
        age = (datetime.fromisoformat(ad["last_seen"]) - old["observed"]).days
        totals["age_le_7d"] += age <= 7
        totals["age_8_to_90d"] += 7 < age <= 90
        totals["age_over_90d"] += age > 90
        totals["year_only_in_archive"] += old["building_year"] is not None
        totals["historical_pin_only"] += old["latitude"] is not None and not ad["pin"]
        if old["latitude"] is not None and ad["pin"]:
            totals["both_have_pin"] += 1
            totals["pin_changed"] += (ad["lat"], ad["lng"]) != (old["latitude"], old["longitude"])
        record = details.get(k, {})
        ref = record.get("ref", {}) if record.get("result") == "matched" else {}
        case = {}
        for field in ("floor", "vat"):
            prior = old[field] if field == "floor" or old[field] in BINARY else None
            saved = ad[field] if field == "floor" or ad[field] in BINARY else None
            note = record.get(field, {})
            after = saved
            if note.get("status") == "conflict" or ("value" in note and saved not in (None, note["value"])):
                after = None
            elif note.get("status") == "structured":
                after = note["value"]
            if prior is not None and saved is None:
                totals["historical_" + field + "_only"] += 1
                totals["still_missing_" + field] += after is None
            if ref.get(field) is not None:
                case[field] = (saved, prior, after, ref[field])
        score_rows.append(case)
    for field in ("floor", "vat"):
        sample = [case[field] for case in score_rows if field in case]
        reference[field] = {stage: score((r[i], r[3]) for r in sample)
                            for i, stage in enumerate(("saved", "archive", "undisputed"))}
    return dict(latest_archived=totals, repeated_id_changes=drift, on_fresh_labels=reference)


def report(rows, omitted, current, details, directory=None):
    history = defaultdict(list)
    for r in rows:
        history[identity(r)].append(r)
    shops = {key(r): r for r in current if r["kind"] == "Shop"}
    result = {
        "coverage": coverage(rows), "geopulse_copies_excluded": omitted,
        "earliest": min(r["observed"] for r in rows).isoformat(),
        "latest": max(r["observed"] for r in rows).isoformat(),
        "by_provider": {name: coverage([r for r in rows if r["provider"] == name]) for name in ("cc", "wayback")},
        "by_portal": {name: coverage([r for r in rows if r["portal"] == name]) for name in {r["portal"] for r in rows}},
        "current": compare(history, shops, details),
        "pilot": compare(history, {k: a for k, a in shops.items() if shop(a)}, details),
        "transfers": 0,
    }
    if directory and (directory / "archive-unseen.jsonl").exists():
        groups = selection(rows, current, directory)
        subset = bind(current, read(directory / "archive-unseen.jsonl"), groups=groups, require_panel=True)
        if subset.keys() & details.keys():
            raise ValueError("archive validation overlaps earlier sample")
        observed = {k: v for k, v in subset.items() if v["result"] == "matched"}
        result["unseen"] = {
            "sha256": digest(subset.values()), "attempted": len(subset),
            "outcomes": Counter(r["result"] for r in subset.values()),
            "exposure": compare(history, {k: shops[k] for k in subset}, subset),
            "status": {f: Counter(r[f]["status"] for r in observed.values()) for f in ("floor", "vat")},
            "attributes": {f: score((r.get("attributes", {}).get(f), r["ref"].get("attributes", {}).get(f))
                                    for r in observed.values())
                           for f in ("storeys", "year", "construction", "tec", "gas")},
            "field_labels": Counter(f for r in observed.values() for f in r["ref"].get("visible", [])),
        }
    return result


def street_sql(rows):
    from api import legacy

    old = legacy("market_street_clue").split(chr(96))[1]
    new = (Path(__file__).parents[1] / "internal/handler/market_street_clue.sql").read_text()
    print("""BEGIN;
CREATE TEMP TABLE examples(source text,external_id text,url text,neighborhood text,hint text) ON COMMIT DROP;
COPY examples FROM STDIN WITH (FORMAT CSV);""")
    writer = csv.writer(sys.stdout, lineterminator="\n")
    for r in rows:
        if r["portal"] == "imot":
            writer.writerow([*identity(r), r["listing_url"], r["district_raw"], r["street_hint"]])
    print(r"\.")
    print(f"""
WITH p AS (
 SELECT *, 'active' AS lifecycle,0 AS missing_count,NULL::int AS location,'Shop' AS category
 FROM examples
), simulated AS (
 SELECT *,({old}) AS previous,({new}) AS proposed FROM p
)
SELECT json_build_object('source',source,'samples',count(*),
 'standard_url',count(*) FILTER(WHERE url LIKE 'https://www.imot.bg/obiava-%'),
 'archived_hint',count(hint),'previous',count(previous),'proposed',count(proposed),
 'no_reference',count(*) FILTER (WHERE proposed IS NOT NULL AND hint IS NULL),
 'mismatched_slug',count(*) FILTER(WHERE proposed IS NOT NULL AND hint IS NOT NULL
  AND (proposed->>'kind')||'-'||replace(proposed->>'name',' ','-')<>hint),
 'proposed_distinct_ids',count(DISTINCT external_id) FILTER(WHERE proposed IS NOT NULL))
FROM simulated GROUP BY source ORDER BY source;
ROLLBACK;""")


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("archive", type=Path)
    cli.add_argument("snapshot", type=Path)
    cli.add_argument("--ledgers", type=Path)
    cli.add_argument("--sql", action="store_true", help="emit a hypothetical URL-only layout comparison")
    cli.add_argument("--street-results", type=Path)
    args = cli.parse_args()
    history, omitted = release(args.archive)
    if args.sql:
        street_sql(history)
    else:
        current = read(args.snapshot)
        data = report(history, omitted, current, latest_checks(current, args.ledgers) if args.ledgers else {},
                      args.ledgers)
        if args.street_results:
            data["url_layout"] = [json.loads(line) for line in args.street_results.read_text().splitlines()]
        print(render(data), end="")
