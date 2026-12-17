#!/usr/bin/env python3
"""Read Sofia's public shop catalogue and publish only monthly rentals to stdout."""
import argparse
from dataclasses import asdict
from datetime import datetime, timezone
from decimal import Decimal
import re
import sys
from urllib.parse import urljoin

import httpx
from scrape_address import (AGENT, MAX_PAGES, Observation, Reader, amount,
                            coordinates, document, emit, label)

ROOT = "https://www.bulgarianproperties.com"
CATALOG = ROOT + "/Shops_in_the_town_of_Sofia/index"
SEARCH = CATALOG + ".html"
VERSION = "bgproperties-v1"
CARD_PATH = re.compile(r"/[A-Za-z_]+_in_Bulgaria/AD([1-9]\d*)BG_[A-Za-z_]+_for_rent_in_Sofia\.html")
NUMBER = r"[\d ]+(?:[.,]\d{1,2})?"


def text(node):
    if node is None:
        raise ValueError("missing field")
    return " ".join(node.get_text(" ", strip=True).split())


def decimal(value):
    return amount(value.replace(" ", "").replace(",", "."))


def check_page(html, url):
    soup = document(html)
    canonical = soup.select_one('link[rel="canonical"]')
    if not canonical or urljoin(ROOT, canonical["href"]) != url:
        raise ValueError("unexpected canonical page")
    return soup


def parse_rent(card, observed):
    url = urljoin(ROOT, card.select_one("a.title")["href"])
    match = CARD_PATH.fullmatch(url.removeprefix(ROOT))
    if not url.startswith(ROOT + "/") or not match or match[1] != card["data-preference-prop-id"]:
        raise ValueError("unexpected offer identity")
    location = re.fullmatch(r"Sofia(?:\s*,\s*Quarter (.+))?", text(card.select_one("span.location")))
    if not location:
        raise ValueError("unexpected location")
    kind = label(text(card.select_one(".type")).removeprefix("Type of property: "))
    size = text(card.select_one(".size"))
    area = re.search(r"Area:\s*(" + NUMBER + r")(?:\s*[-–]\s*(" + NUMBER + r"))?\s*m\s*[2²]", size)
    if not area:
        raise ValueError("unknown area")
    lower = decimal(area[1])
    upper = decimal(area[2]) if area[2] else None
    if upper and Decimal(upper) <= Decimal(lower):
        raise ValueError("invalid area range")
    floor = None
    if re.search(r"ground\s*floor", size, re.I):
        floor = 0
    elif "basement" in size.lower():
        floor = -1
    elif level := re.search(r"Floor:\s*(-?\d+)", size):
        floor = int(level[1])

    prices = card.select_one(".property-prices")
    raw = text(prices.select_one(".new-price") or prices.select_one(".regular-price"))
    pricing = re.fullmatch(r"(from )?(?:€\s*(" + NUMBER + r")|(" + NUMBER + r")\s*€|on request)\s*/month", raw, re.I)
    if not pricing:
        raise ValueError("unexpected rent units")
    price = decimal(pricing[2] or pricing[3]) if pricing[2] or pricing[3] else None
    note = text(prices).lower()
    vat = "excluded" if "without vat" in note else "included" if "with vat" in note else "unknown"
    row = asdict(Observation(int(match[1]), url, kind, label(location[1]) if location[1] else None,
                            lower, price, None, None, "none", floor, observed, vat=vat))
    if upper:
        row["area_max_sqm"] = upper
    if pricing[1]:
        row["price_from"] = True
    return row


def enrich(row, html):
    soup = check_page(html, row["url"])
    if not soup.h1:
        raise ValueError("unrecognized detail")
    # Detail characteristics are separate from suggested listings and nearby cards.
    if row.get("floor") is None:
        levels = [text(c.select_one(".value")) for c in soup.select(".characteristic")
                  if c.select_one(".label") and text(c.select_one(".label")).lower() == "floor"
                  and c.select_one(".value")]
        if len(levels) == 1:
            level = re.fullmatch(r"(ground\s*floor|basement|-?\d{1,3})(?: of \d+)?", levels[0].lower())
            if level:
                row["floor"] = (0 if level[1].startswith("ground") else
                                -1 if level[1] == "basement" else int(level[1]))
    maps = soup.select('[data-src^="https://www.google.com/maps?q="], iframe[src^="https://www.google.com/maps?q="]')
    if maps:
        if len(maps) != 1:
            raise ValueError("ambiguous location")
        pin = re.search(r"\?q=([\d.]+),([\d.]+)(?:&|$)", maps[0].get("data-src") or maps[0]["src"])
        if not pin:
            raise ValueError("invalid map")
        row["lat"], row["lng"] = coordinates(pin[1], pin[2])
        row["geo_source"] = "listing_page"


def collect(fetch, observed):
    seen = set()
    rows, counts = [], []
    for page in range(MAX_PAGES):
        url = CATALOG + (str(page) if page else "") + ".html"
        soup = check_page(fetch(url), url)
        coverage = re.search(r"(\d+) from (\d+) results", text(soup.select_one(".button-wrapper")))
        if not coverage:
            raise ValueError("unknown catalogue size")
        if not page:
            total = int(coverage[2])
        cards = soup.select(".component-property-item")
        if (int(coverage[2]) != total or int(coverage[1]) != (page + 1) * 30
                or not cards or len(cards) != min(30, total - len(seen))):
            raise ValueError("incomplete catalogue")
        start = len(rows)
        for card in cards:
            key = card["data-preference-prop-id"]
            if not key.isdigit() or key in seen:
                raise ValueError("duplicate or invalid card")
            seen.add(key)
            status = text(card.select_one(".top-labels .standard-label"))
            if status == "For rent":
                rows.append(parse_rent(card, observed))
            elif status != "For sale":
                raise ValueError("unknown listing status")
        counts.append(len(rows) - start)
        if len(seen) == total:
            break
    if len(seen) != total or not rows:
        raise ValueError("incomplete or empty scan")
    for row in rows:
        enrich(row, fetch(row["url"]))
    return [dict(version=VERSION, search=SEARCH, pages=counts, last_page=len(counts),
                 total=len(rows), observed_at=observed), *rows]


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--live", action="store_true", required=True)
    parser.parse_args()
    try:
        with httpx.Client(headers={"User-Agent": AGENT, "Accept-Language": "en"},
                          timeout=20, follow_redirects=False, trust_env=False) as client:
            reader = Reader(client, root=ROOT, encoding="iso-8859-1")
            emit(collect(reader.fetch, datetime.now(timezone.utc).isoformat()))
    except (ValueError, KeyError, TypeError, AttributeError, ArithmeticError, httpx.HTTPError) as exc:
        reason = str(exc) if type(exc) is ValueError and re.fullmatch(r"[a-zA-Z0-9 -]{1,60}", str(exc)) else "invalid response"
        sys.exit(f"BulgarianProperties scan failed: {reason}")
