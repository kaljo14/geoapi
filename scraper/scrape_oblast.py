"""Sale catalogues around Sofia, isolated from Sofia city scan lifecycles."""
import argparse
from dataclasses import asdict
from datetime import datetime, timezone
from decimal import Decimal
from pathlib import Path
import re
import sys
from urllib.parse import unquote

import httpx
import recovery
import scrape_address as common
import scrape_bgproperties as bg
import scrape_imot as imot
import scrape_imoti as imoti
import scrape_sales as sales

ADDRESS = common.ROOT + "/sale/sofiya/r22?estateTypes=6,15"
BG = bg.ROOT + "/Properties_near_the_town_of_Sofia/index.html"
IMOTI = imoti.SALE + "-област"


def address_sales(fetch, observed):
    def load(page):
        html = fetch(f"{ADDRESS}&sort=price&page={page}")
        last, total, items = common.search_page(html, page, max_pages=500, max_offers=10000)
        if last != (total + 23) // 24 or len(items) != min(24, total - (page - 1) * 24):
            raise ValueError("incomplete Address regional catalogue")
        cards = {}
        for item in items:
            key = str(item["id"])
            if (key in cards or item["operation_id"] != 1 or item["region_id"] not in (22, 23)
                    or item["estateTypeLabel"] not in ("Къща/Вила", "Парцел/Терен")):
                raise ValueError("unexpected Address regional scope")
            # r22 includes the capital (23). Count those cards for page integrity only.
            row = None
            if item["region_id"] == 22 and item["is_active"] != 0:
                row = asdict(common.adapt(item, observed, sale=True, oblast=True))
                common.with_cover(row, item.get("imageUrl370"))
            cards[key] = row
        return last, total, cards

    return sales.assemble_address(load, observed, source="address_oblast", search=ADDRESS)


# 'Near Sofia' also contains other provinces. Only named settlements verified
# against Sofia Oblast (EKATTE SFO) may be published from this catalogue.
# NSI ek_atte.json, oblast=SFO, unique name|name_en pairs, 2026-12-23.
# https://www.nsi.bg/nrnm/ekatte/zip/download?files_type=json
SETTLEMENTS = {name.casefold() for line in Path(__file__).with_name("sofia_oblast.txt").read_text(
    encoding="utf-8").splitlines() for name in line.split("|")}
SETTLEMENTS.update({"gorna vasilica", "gara elin pelin", "v.z. yarema"})
BG_TYPES = {"House", "Houses", "Villa", "Agricultural land", "Investment land", "Regulated plot",
            "Industrial plot", "Land"}


def bg_sales(fetch, observed):
    seen, counts, rows = set(), [], []
    for page in range(bg.MAX_PAGES):
        url = BG if not page else BG.removesuffix(".html") + str(page) + ".html"
        soup = bg.check_page(fetch(url), url)
        coverage = re.search(r"(\d+) from (\d+) results", bg.text(soup.select_one(".button-wrapper")))
        if not coverage:
            raise ValueError("missing Bulgarian Properties coverage")
        if not page:
            total = int(coverage[2])
        cards = soup.select(".component-property-item")
        if (int(coverage[2]) != total or int(coverage[1]) != min(total, (page + 1) * 30)
                or len(cards) != min(30, total - len(seen))):
            raise ValueError("incomplete regional catalogue")
        start = len(rows)
        for card in cards:
            key = card["data-preference-prop-id"]
            if not key.isdigit() or key in seen:
                raise ValueError("duplicate or invalid regional ID")
            seen.add(key)
            status = bg.text(card.select_one(".top-labels .standard-label"))
            if status not in ("For sale", "For rent"):
                raise ValueError("unknown listing status")
            kind = bg.text(card.select_one(".type")).removeprefix("Type of property: ")
            if status != "For sale" or kind not in BG_TYPES:
                continue
            location = [s.strip() for s in bg.text(card.select_one("span.location")).split(",")]
            if len(location) != 2:
                continue
            town = location[1] if location[0] == "Near Sofia" else location[0] if location[1] == "Sofia" else ""
            if town.casefold() in SETTLEMENTS:
                rows.append(bg.parse_rent(card, observed, sale=True, settlement=town))
        counts.append(len(rows) - start)
        if len(seen) == total:
            return sales.scan("bgproperties_oblast", BG, counts, rows, observed)
    raise ValueError("regional catalogue truncated")


def imoti_sales(fetch, observed):
    rows, counts, seen = [], [], set()
    for page in range(1, 101):
        doc = common.document(fetch(IMOTI if page == 1 else f"{IMOTI}/page:{page}"))
        total = int(imoti.text(doc.select_one(".tag-inline > span")))
        if page == 1:
            expected, last = total, (total + 11) // 12
        cards = doc.select(".products-container article.product-classic")
        current = [unquote(a["href"]) for a in doc.select(".pagination-custom a.active")]
        if (total != expected or not 1 <= last <= 100 or len(cards) != min(12, total - len(seen))
                or (last > 1 and current != [f"{IMOTI}/page:{page}"])):
            raise ValueError("incomplete Imoti regional catalogue")
        start = len(rows)
        for card in cards:
            key, row = imoti.card_data(card, True, observed, oblast=True)
            if key in seen:
                raise ValueError("duplicate Imoti regional listing")
            seen.add(key)
            if row and re.sub(r"^(?:с|гр)\.\s*", "", row["neighborhood"].casefold()) != "софия":
                # A few cards show unit prices in the total field or a sentinel.
                price = Decimal(row["price_eur"])
                if price < 1000 or price == Decimal("9999999.99"):
                    print("Imoti suspect regional price", key, file=sys.stderr)
                    row["price_eur"] = None
                rows.append(row)
        counts.append(len(rows) - start)
        if page == last:
            return sales.scan("imoti_oblast", IMOTI, counts, rows, observed)
    raise ValueError("regional Imoti catalogue truncated")


def home_sales(fetch, observed):
    manifest, *cards = sales.home_sales(fetch, observed, oblast=True)
    counts, rows = [], []
    start = 0
    for count in manifest["pages"]:
        before = len(rows)
        for row in cards[start:start + count]:
            name = re.sub(r"^(?:city |village (?:of )?)|(?: village|, city)$", "",
                          (row["neighborhood"] or "").casefold())
            if name and name not in {"sofia", "софия"}:
                rows.append(row)
        counts.append(len(rows) - before)
        start += count
    if {r["property_type"] for r in rows} != {"Къща", "Парцел/Терен"}:
        raise ValueError("empty regional Home2U category")
    return sales.scan("home2u_oblast", manifest["search"], counts, rows, observed)


SOURCES = {
    "address_oblast_sale": (common.ROOT, "utf-8", address_sales),
    "bgproperties_oblast_sale": (bg.ROOT, "iso-8859-1", bg_sales),
    "home2u_oblast_sale": ("https://home2u.bg", "utf-8", home_sales),
    "imoti_oblast_sale": (imoti.ROOT, "utf-8", imoti_sales),
    "imot_oblast_sale": (imot.ROOT, "cp1251", None),
}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--live", action="store_true", required=True)
    parser.add_argument("source", choices=SOURCES)
    source = parser.parse_args().source
    root, encoding, collect = SOURCES[source]
    language = "en" if root in (bg.ROOT, "https://home2u.bg") else "bg"
    with httpx.Client(headers={"User-Agent": common.AGENT, "Accept-Language": language},
                      timeout=30, trust_env=False) as client:
        reader = common.Reader(client, root=root, encoding=encoding, sales=True)
        if collect:
            common.emit(collect(reader.fetch, datetime.now(timezone.utc).isoformat()))
        else:
            common.emit(recovery.collect(lambda cache: imot.live(reader.fetch, True, cache, oblast=True), source))
