"""Public Home2U Sofia shop and office rentals. Emit only a complete scan."""
import argparse
import json
import re
from datetime import datetime, timezone
from decimal import Decimal

import httpx
from bs4 import BeautifulSoup
from scrape_address import AGENT, Reader, card_photos, with_photos, whole_field
from listing_fields import floor_value

BASE = "https://home2u.bg/en/"
SEARCH = BASE + "shops-for-rent-in-sofia/"
CATEGORIES = [(SEARCH, "shop", "Магазин"), (BASE + "offices-for-rent-in-sofia/", "office", "Офис")]


def text(node):
    return " ".join(node.stripped_strings)


def parse(html, category, kind, observed):
    soup = BeautifulSoup(html, "html.parser")
    if category + " for rent in sofia" not in text(soup.h1).lower():
        raise ValueError("unexpected Home2U catalogue")
    cards = soup.select(".js-properties-listing .card-property")
    if not cards or soup.select_one(".js-pagination-link") or len(cards) >= 16:
        raise ValueError("empty or potentially paginated Home2U inventory")
    yield from parse_cards(cards, kind, observed)


def parse_cards(cards, kind, observed, *, sale=False, region="Sofia"):
    for card in cards:
        url = card.select_one(".card-property__gallery a")["href"]
        if sale and url.startswith(BASE + "project/"):
            continue  # Projects recur in several apartment categories.
        slug = r"(?:[a-z0-9-]|%[89a-fA-F][0-9a-fA-F])+" if sale else r"[a-z0-9-]+"
        if not re.fullmatch(re.escape(BASE) + "property/" + slug + "/", url):
            raise ValueError("unexpected listing URL")
        location = text(card.select_one(".card-property__body-meta"))
        district, city = (None, region) if sale and location == region else location.rsplit(" | ", 1)
        if sale and district == region:
            district, city = city, district
        price = re.fullmatch(r"€\s*([0-9]{1,3}(?:,[0-9]{3})*|[0-9]+)", text(card.select_one(".card-property__body-price strong")))
        detail_field = card.select_one(".card-property__body-details")
        details = text(detail_field)
        area = re.search(r"Area ([0-9]+(?:\.\d+)?) m\s*2", details)
        levels = re.findall(r"\bFloor:?\s+(Ground Floor|.+?)(?=\s+(?:Area|Rooms?|Bedrooms?|Bathrooms?|Floor)\b|$)", details, re.I)
        floor = floor_value(levels[0]) if len(levels) == 1 and whole_field(detail_field) else None
        if re.search(r"\b(?:garage|storage|parking|basement|entrance|access|top|total)\s+floor\b", details, re.I):
            floor = None
        if city != region or not price or (not area and not sale):
            raise ValueError("incomplete or out-of-scope Home2U card")
        row = dict(offer_id=int(card.select_one(".js-follow")["data-post-id"]), url=url,
                   property_type=kind, neighborhood=district, area_sqm=f"{Decimal(area[1]):.2f}" if area else "",
                   price_eur=f"{int(price[1].replace(',', ''))}.00",
                   floor=floor,
                   lat=None, lng=None, geo_source="none", transaction="sale" if sale else "rent", period="total" if sale else "month",
                   currency="EUR", vat="unknown", scraped_at=observed)
        yield with_photos(row, card_photos(card, ".card-property__gallery img"))


def collect(fetch, observed):
    pages = [list(parse(fetch(url), category, kind, observed)) for url, category, kind in CATEGORIES]
    rows = [row for page in pages for row in page]
    for key in ("offer_id", "url"):
        if len({r[key] for r in rows}) != len(rows):
            raise ValueError("duplicate Home2U listing")
    return [dict(version="home2u-v1", search=SEARCH, pages=list(map(len, pages)),
                 last_page=len(pages), total=len(rows), observed_at=observed), *rows]


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--live", action="store_true", required=True)
    parser.parse_args()
    with httpx.Client(headers={"User-Agent": AGENT}, timeout=30, trust_env=False) as client:
        reader = Reader(client, root=BASE.removesuffix("/en/"))
        for record in collect(reader.fetch, datetime.now(timezone.utc).isoformat()):
            print(json.dumps(record, ensure_ascii=False))
