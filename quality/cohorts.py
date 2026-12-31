"""Definitions shared by the read-only commercial benchmarks."""
import hashlib
import json
import re
from decimal import Decimal
from pathlib import Path


def key(row):
    return row["source"], row["id"]


def observation_sql(rows, template):
    ids = [r["obs_id"] for r in rows]
    if not ids or len(ids) != len(set(ids)) or any(type(i) is not int or i <= 0 for i in ids):
        raise ValueError("unusable observation key")
    return template.read_text().replace(":ids", ",".join(map(str, ids)))


def read(path):
    rows = [json.loads(line) for line in Path(path).read_text().splitlines() if line]
    if not rows or len(set(map(key, rows))) != len(rows):
        raise ValueError("empty input or repeated listing identity")
    return rows


def digest(rows):
    # Include the source (rent and sale IDs are different namespaces).
    ids = sorted(map(key, rows))
    return hashlib.sha256(json.dumps(ids, separators=(",", ":")).encode()).hexdigest()


def shop(r, low=50, high=150, cap=2000):
    return (r["market"] == "rent" and r["kind"] == "Shop" and r["price"] is not None
            and Decimal(r["price"]) <= cap and bool(r["area"])
            and Decimal(r["area"]) <= high and low <= Decimal(r["max_area"] or r["area"]))


def panels(rows):
    return {"rent": [r for r in rows if r["market"] == "rent"],
            "sale": [r for r in rows if r["market"] == "sale"],
            "shops": [r for r in rows if r["market"] == "rent" and r["kind"] == "Shop"],
            "small": [r for r in rows if shop(r, 30, 60, 1900)],
            "pilot": [r for r in rows if shop(r)],
            "pilot_core": [r for r in rows if shop(r) and (r["district"] or "").strip().casefold()
                           in ("център", "лозенец", "center", "tsentar", "centre", "lozenets")]}


def date_streets(rows):
    return {"date_streets": [r for r in rows if r["clue"] and re.match(r"[0-9]+ ", r["clue"]["name"])]}


def validation(rows, cards):
    """Unseen, fixed-size holdout and a separate numbered-street challenge."""
    excluded = {key(r) for sample in (assignment(rows), date_streets(rows))
                for group in sample.values() for r in group} | set(map(key, cards))
    available = [r for r in rows if r["source"] in ("imot", "imot_sale") and not r["missing"]]
    numbered = [r for r in available if re.search(r"-ul-[1-9][0-9]{0,2}$", r["url"])]
    excluded.update(map(key, numbered))
    samples = {}
    for market in ("rent", "sale"):
        items = []
        pool = sorted((r for r in available if key(r) not in excluded and r["market"] == market
                       and r["price"] and r["area"] and not r["price_from"] and not r["max_area"]),
                      key=lambda r: hashlib.sha256(("confirm-v1/" + "/".join(key(r))).encode()).digest())
        common = ("Office", "Склад", "Заведение", "Shop")
        for kind in (*common, "other"):
            items.extend([r for r in pool if (r["kind"] if r["kind"] in common else "other") == kind][:8])
        samples["validation_" + market] = items
    samples["numbered_streets"] = numbered  # May overlap earlier work. Never pool.
    return samples


def follow_up(rows, directory):
    """Recheck only outcomes affected by prose or new header handling."""
    earlier = {}
    headers = []
    selected = set()
    for path in ("confirmed", "dates", "validation"):
        for item in read(Path(directory) / (path + ".jsonl")):
            if item["result"] != "matched":
                continue
            k = key(item)
            earlier[k] = item
            if (item["cues"] or item["group"] == "numbered_streets"
                    or any(item[field]["status"] in ("text", "conflict") for field in ("floor", "vat"))):
                selected.add(k)
            if item["ref"].get("street") and item["group"] != "numbered_streets":
                headers.append(k)
    selected.update(sorted(headers, key=lambda k: hashlib.sha256(("/".join(k)).encode()).digest())[:15])
    ads = {key(r): r for r in rows}
    if any(earlier[k]["obs_id"] != ads[k]["obs_id"] or ads[k]["missing"] for k in selected):
        raise ValueError("unmatched follow-up")
    return {"follow_up": [ads[k] for k in sorted(selected)]}


def identity_audit(rows, directory):
    """Small regression sample, not additional coverage or unseen validation."""
    earlier = {}
    for stem in ("confirmed", "dates", "validation", "follow-up"):
        earlier.update({key(item): item for item in read(Path(directory) / (stem + ".jsonl"))})
    checked = sorted((r for r in rows if key(r) in earlier and earlier[key(r)]["result"] == "matched"),
                     key=lambda r: hashlib.sha256(("identity-v1/" + "/".join(key(r))).encode()).digest())

    sample = assignment(rows)["location_review"]
    for predicate in (
        lambda r, a: a.get("header") and re.fullmatch(r"ул\. [1-9][0-9]{0,2}", a["header"]),
        lambda r, a: a.get("header"),
        lambda r, a: a["vat"]["status"] == "text",
        lambda r, a: a["vat"]["status"] == "conflict",
        lambda r, a: r["market"] == "sale",
        lambda r, a: shop(r),
    ):
        sample.extend([r for r in checked if r not in sample and predicate(r, earlier[key(r)])][:2])
    if any(earlier[key(r)]["obs_id"] != r["obs_id"] or r["missing"] for r in sample):
        raise ValueError("unmatched identity audit")
    return {"identity_audit": sample}


def final_validation(rows, directory):
    """Unseen pages reserved for the last paired price/identity recheck."""
    excluded = {key(r) for stem in ("confirmed", "dates", "validation", "cards", "card-check")
                for r in read(Path(directory) / (stem + ".jsonl"))}
    available = sorted(
        (r for r in rows if r["source"] in ("imot", "imot_sale") and not r["missing"]
         and key(r) not in excluded and r["price"] and r["area"] and not r["price_from"] and not r["max_area"]),
        key=lambda r: hashlib.sha256(("terms-v1/" + "/".join(key(r))).encode()).digest())
    groups = {}
    common = ("Office", "Склад", "Заведение", "Shop")
    for market in ("rent", "sale"):
        sample = []
        for kind in (*common, "other"):
            sample.extend([r for r in available if r["market"] == market
                           and (r["kind"] if r["kind"] in common else "other") == kind][:4])
        groups["final_" + market] = sample
    return groups


def assignment(rows):
    """Fixed order. No selection by parser success, and no reserve substitutions."""
    def sort_key(r):
        return hashlib.sha256(("commercial-v1/" + "/".join(key(r))).encode()).digest()

    available = [r for r in rows if not r["missing"] and r["source"] in ("imot", "imot_sale")]
    groups = {"pilot": sorted((r for r in available if shop(r)), key=sort_key)}
    for market in ("rent", "sale"):
        pool = sorted((r for r in available if not shop(r) and r["price"] and r["area"]
                       and r["market"] == market and r["location_category"] not in ("building", "conflict")),
                      key=sort_key)
        groups[market + "_control"] = []
        for kind in ("Office", "Склад", "Заведение", "other"):
            def classify(r):
                return r["kind"] if r["kind"] in ("Office", "Склад", "Заведение", "Shop") else "other"
            groups[market + "_control"].extend([r for r in pool if classify(r) == kind][:10])
        if market == "sale":
            groups["sale_control"].extend([r for r in pool if r["kind"] == "Shop"][:10])
    groups["location_review"] = sorted((r for r in available if r["location_category"] in ("building", "conflict")),
                                        key=sort_key)
    return groups
