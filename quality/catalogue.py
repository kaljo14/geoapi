"""Small opt-in Imot card/detail cross-check. Never used by collection.

First take all eligible stable IDs from fixed, separate catalogue pages.
Then sample up to 15 IDs per type of card result. Use the same ID gates
as the detail study and keep only coded outcomes in the private ledger.
"""
import argparse
from collections import Counter
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re

import httpx
from lxml import html

from cohorts import key, read
from recheck import AGENT, PORTALS, Reader, compare, identity
import scrape_imot as imot

PAGES = {
    "imot": ("tsentar/p-2", "manastirski-livadi", "mladost-4", "poligona", "iztok"),
    "imot_sale": ("tsentar/p-2", "manastirski-livadi", "mladost-4", "voenna-rampa", "studentski-grad"),
}


def legacy(details):
    floor = re.search(r', (-?\d{1,2})-[а-я]+ ет\.', details[:85])
    return int(floor[1]) if floor else None


def inspect(body, url, source, snapshot):
    _, cards = imot.page_data(body, url)
    doc = html.fromstring(body)
    nodes = doc.xpath('//div[starts-with(@id,"ida") and contains(@class,"item")]')
    summary = Counter(cards=len(cards))
    records = []
    for node, card in zip(nodes, cards, strict=True):
        if not identity("https:" + card["url"]):
            continue
        summary["commercial"] += 1
        check = datetime.now(timezone.utc).isoformat()
        ad = imot.adapt(card, check, source == "imot_sale")
        r = snapshot.get((source, str(ad["offer_id"])))
        if not r or r["missing"]:
            summary["not_in_snapshot_or_missed"] += 1
            continue
        if not all(r[k] == ad[attr] for k, attr in (
                ("url", "url"), ("district", "neighborhood"), ("raw_kind", "property_type"),
                ("area", "area_sqm"), ("price", "price_eur"), ("currency", "currency"),
                ("transaction", "transaction"), ("period", "period"))) or not r["price"] or not r["area"]:
            summary["different_or_incomplete"] += 1
            continue
        info, = node.xpath('.//div[@class="info"]')
        before = legacy(imot.text(info).split('тел.:')[0].strip(' ,'))
        level = card["floor"]
        group = ("absent" if level is None else "named" if level <= 0 else "numeric")
        records.append(dict(source=source, id=r["id"], obs_id=r["obs_id"], group=group, checked_at=check,
                            before=before, after=level, saved=r["floor"], card_vat=ad["vat"], saved_vat=r["vat"]))
    return records, summary


def sample(records):
    def rank(r):
        return hashlib.sha256(("cards-v1/" + "/".join(key(r))).encode()).digest()

    for group in ("named", "numeric", "absent"):
        yield from sorted((r for r in records if r["group"] == group), key=rank)[:15]


def check(rows, outfile):
    snapshot = {key(r): r for r in rows}
    root, encoding = PORTALS["imot"]
    os.umask(0o077)
    counts, records = Counter(), {}
    with outfile.open("x", encoding="utf-8") as out, httpx.Client(
            headers={"User-Agent": AGENT, "Accept-Language": "bg"}, timeout=15, trust_env=False,
            follow_redirects=False) as client:
        reader = Reader(client, root=root, encoding=encoding)
        reader.delays = ()
        for source, pages in PAGES.items():
            base = imot.RENT if source == "imot" else imot.SALE
            for path in pages:
                url = base + "/" + path
                matched, stats = inspect(reader.fetch(url), url, source, snapshot)
                counts.update(stats)
                for record in matched:
                    if key(record) in records:
                        counts["duplicates"] += 1
                        if record["after"] != records[key(record)]["after"]:
                            raise ValueError("conflicting floors on repeated cards")
                    records[key(record)] = record
                print(source, path, dict(stats), len(matched), flush=True)
        for i, record in enumerate(sample(records.values()), 1):
            ad = snapshot[key(record)]
            try:
                result = compare(reader.fetch(ad["url"]), ad)
            except ValueError as exc:
                if str(exc) not in ("HTTP 404", "HTTP 410", "HTTP 301", "HTTP 302"):
                    raise
                result = {"result": "unavailable"}
            record["detail"] = result["result"]
            if result["result"] == "matched":
                record["ref"] = {k: result["ref"].get(k) for k in ("floor", "vat")}
                record["checked_floor"] = result["floor"]
                record["checked_vat"] = result["vat"]
            print(i, record["group"], record["detail"], flush=True)
        for record in records.values():
            print(json.dumps(record), file=out)
    print("summary", json.dumps(counts, sort_keys=True))


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("snapshot", type=Path)
    cli.add_argument("out", type=Path)
    cli.add_argument("--live", action="store_true", required=True, help="only after confirming permission")
    args = cli.parse_args()
    check(read(args.snapshot), args.out)
