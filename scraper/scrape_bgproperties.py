#!/usr/bin/env python3
"""Read Sofia's public shop catalogue and publish only monthly rentals to stdout."""
import argparse
import json
from dataclasses import asdict
from datetime import datetime, timezone
from decimal import Decimal
import re
import sys
from urllib.parse import parse_qsl, urljoin, urlsplit

import httpx
from bs4 import NavigableString
from listing_fields import floor_value
from scrape_address import (AGENT, MAX_PAGES, Observation, Reader, amount, card_photos, with_photos, bg_gallery,
                            coordinates, document, emit, label, primary_field, whole_field)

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
    canonical = soup.select('link[rel~="canonical"]')
    if len(canonical) != 1 or urljoin(ROOT, canonical[0].get("href", "")) != url:
        raise ValueError("unexpected canonical page")
    return soup


def catalogue_url(catalog, page):
    return catalog + (str(page) if page else "") + ".html"


def catalogue_cards(soup, catalog, page, total, *, regional=False):
    """Validate the whole page before any geography or listing filters."""
    end = (page + 1) * 30
    wrappers = soup.select(".button-wrapper")
    counters = soup.select(".component-list-properties-toolbar .results .count")
    if len(wrappers) > 1 or len(counters) > 1:
        raise ValueError("ambiguous catalogue size")
    toolbar = text(counters[0]) if counters else None
    if toolbar is not None and not re.fullmatch(r"[1-9][0-9]*", toolbar):
        raise ValueError("invalid catalogue total")
    if wrappers:
        coverage = re.findall(r"\b(\d+) from (\d+) results\b", text(wrappers[0]))
        if len(coverage) != 1:
            raise ValueError("unknown catalogue size")
        shown, reported = map(int, coverage[0])
        if shown != (min(reported, end) if regional else end) or (toolbar and int(toolbar) != reported):
            raise ValueError("inconsistent catalogue coverage")
    else:
        # A missing footer is safe only with an independent total and the
        # correct page links. Never infer the end from a short response.
        if not toolbar:
            raise ValueError("missing catalogue coverage")
        reported = int(toolbar)
        for rel, neighbor, present in (("prev", page - 1, page > 0), ("next", page + 1, end < reported)):
            links = [urljoin(ROOT, node.get("href", "")) for node in soup.select(f'link[rel="{rel}"]')]
            if links != ([catalogue_url(catalog, neighbor)] if present else []):
                raise ValueError("inconsistent catalogue pagination")
    cards = soup.select(".component-property-item")
    if (total is not None and reported != total or not page * 30 < reported <= MAX_PAGES * 30
            or len(cards) != min(30, reported - page * 30)):
        raise ValueError("incomplete catalogue")
    return reported, cards


SALE_PATH = re.compile(r"/[A-Za-z0-9_()-]+_in_Bulgaria/AD([1-9]\d*)BG_[A-Za-z0-9_()-]+_for_sale_in_Sofia\.html")
APARTMENT = re.compile(r"(?:(?:[0-9]+-bedroom |large )?apartments?(?: \(various types\))?|studio|(?:two-level )?penthouse)", re.I)


REGIONAL_PATH = re.compile(r"/[A-Za-z0-9_()-]+_in_Bulgaria/AD([1-9]\d*)BG_[A-Za-z0-9_()-]+_for_sale_(?:near_Sofia|in_[A-Za-z_]+)\.html")


def parse_rent(card, observed, *, sale=False, settlement=None):
    url = urljoin(ROOT, card.select_one("a.title")["href"])
    match = (REGIONAL_PATH if settlement else SALE_PATH if sale else CARD_PATH).fullmatch(url.removeprefix(ROOT))
    if not url.startswith(ROOT + "/") or not match or match[1] != card["data-preference-prop-id"]:
        raise ValueError("unexpected offer identity")
    location = re.fullmatch(r"Sofia(?:\s*,\s*Quarter (.+))?", text(card.select_one("span.location")))
    if not location and not settlement:
        raise ValueError("unexpected location")
    kind = label(text(card.select_one(".type")).removeprefix("Type of property: "))
    size_field = card.select_one(".size")
    size = text(size_field)
    area = re.search(r"Area:\s*(" + NUMBER + r")(?:\s*[-–]\s*(" + NUMBER + r"))?\s*m\s*[2²]", size)
    if not area and (not sale or size):
        raise ValueError("unknown area")
    lower = decimal(area[1]) if area else ""
    upper = decimal(area[2]) if area and area[2] else None
    if sale and upper:
        lower, upper = sorted((lower, upper), key=Decimal)
        if lower == upper:
            upper = None
    if upper and Decimal(upper) <= Decimal(lower):
        raise ValueError("invalid area range")
    floor = None
    if area and whole_field(size_field):
        # A basement storage room or a second floor label is not a level.
        remainder = size[area.end():].strip(" ,|")
        level = re.fullmatch(r"(?:floor:\s*)?(.+)", remainder, re.I)
        if level and (re.match("floor:", remainder, re.I) or not re.match(r"-?\d", remainder)):
            floor = floor_value(level[1])

    prices = card.select_one(".property-prices")
    raw = text(prices.select_one(".new-price") or prices.select_one(".regular-price"))
    suffix = "" if sale else r"\s*/month"
    pricing = re.fullmatch(r"(from )?(?:€\s*(" + NUMBER + r")|(" + NUMBER + r")\s*€|on request)" + suffix, raw, re.I)
    if not pricing:
        raise ValueError("unexpected price units")
    price = decimal(pricing[2] or pricing[3]) if pricing[2] or pricing[3] else None
    # Old amounts and service charges can carry their own tax terms.
    # Accept only a standalone note outside price elements.
    remaining = [s for s in prices.find_all(string=True) if type(s) is NavigableString and s.strip()
                 and s.parent.name not in ("script", "style", "noscript")
                 and not s.find_parent(class_=re.compile(r"^(?:old|new|regular)-price$"))
                 and primary_field(s.parent)]
    note = " ".join(" ".join(remaining).casefold().split())
    treatment = re.fullmatch(r"\(?\s*(with|without) vat\s*\)?", note)
    vat = ("excluded" if treatment[1] == "without" else "included") if treatment else "unknown"
    row = asdict(Observation(int(match[1]), url, kind, settlement or (label(location[1]) if location[1] else None),
                            lower, price, None, None, "none", floor, observed, vat=vat))
    if sale:
        row.update(transaction="sale", period="total")
    if upper:
        row["area_max_sqm"] = upper
    if pricing[1]:
        row["price_from"] = True
    return with_photos(row, card_photos(card, "a.image img"))


def enrich(row, html):
    soup = check_page(html, row["url"])
    if len(soup.select("h1")) != 1 or not primary_field(soup.h1):
        raise ValueError("unrecognized detail")
    with_photos(row, bg_gallery(soup))
    # Detail characteristics are separate from suggested listings and nearby cards.
    levels = []
    for c in soup.select(".characteristic"):
        if primary_field(c) and c.select_one(".label") and text(c.select_one(".label")).lower() == "floor":
            values = c.select(".value")
            # A second floor can be loose text just outside the value.
            label_node = c.select_one(".label")
            full = len(values) == 1 and whole_field(c) and text(c) == text(label_node) + " " + text(values[0])
            levels.append(text(values[0]) if full else "")
    if levels:
        detail = floor_value(levels[0]) if len(levels) == 1 else None
        row["floor"] = detail if row.get("floor") in (None, detail) else None
    selector = 'iframe[data-src^="https://www.google.com/maps?"], iframe[src^="https://www.google.com/maps?"]'
    maps = [m for m in soup.select(selector) if primary_field(m)]
    if len(maps) == 1 and row.get("lat") is None and row.get("lng") is None:
        links = {maps[0].get(name) for name in ("src", "data-src")} - {None, "", "about:blank"}
        if len(links) != 1:
            return
        url = urlsplit(links.pop())
        query = parse_qsl(url.query, keep_blank_values=True)
        if url.fragment or [k for k, _ in query if k not in ("z", "output", "hl", "t", "ie", "iwloc")] != ["q"]:
            return
        pin = re.fullmatch(r"([0-9.]+),([0-9.]+)", dict(query)["q"])
        if not pin:
            raise ValueError("invalid map")
        row["lat"], row["lng"] = coordinates(pin[1], pin[2])
        row["geo_source"] = "listing_page"


def catalogue_pins(html):
    # The first page carries the shared map for the catalogue. Pair by portal ID only.
    match = re.search(r"res_text_ajax\s*=\s*(\[\s*\[.*?\]\s*\])\s*;", html, re.S)
    if not match:
        return {}
    pins = {}
    for lat, lng, key, _, link, *_ in json.loads(match[1]):
        if link != ROOT + "/" + key or key in pins:
            raise ValueError("ambiguous catalogue pin")
        if 42.45 <= float(lat) <= 42.95 and 23 <= float(lng) <= 23.65:
            pins[key] = coordinates(lat, lng)
    return pins


def collect(fetch, observed, *, sale=False):
    if not sale:
        return collect_catalogue(fetch, observed, "Shops")
    manifest, *rows = collect_catalogue(fetch, observed, "Apartments")
    houses, *extra = collect_catalogue(fetch, observed, "Houses")
    rows.extend(extra)
    if len({r["offer_id"] for r in rows}) != len(rows):
        raise ValueError("duplicate sale listing across catalogues")
    manifest["pages"].extend(houses["pages"])
    manifest.update(last_page=len(manifest["pages"]), total=len(rows))
    return [manifest, *rows]


def collect_catalogue(fetch, observed, category):
    sale = category != "Shops"
    catalog = CATALOG.replace("Shops", category)
    seen = set()
    rows, counts = [], []
    total = None
    for page in range(MAX_PAGES):
        url = catalogue_url(catalog, page)
        html = fetch(url)
        soup = check_page(html, url)
        if sale and not page:
            pins = catalogue_pins(html)
        total, cards = catalogue_cards(soup, catalog, page, total)
        start = len(rows)
        for card in cards:
            key = card["data-preference-prop-id"]
            if not key.isdigit() or key in seen:
                raise ValueError("duplicate or invalid card")
            seen.add(key)
            status = text(card.select_one(".top-labels .standard-label"))
            if sale and status == "For sale":
                kind = text(card.select_one(".type")).removeprefix("Type of property: ")
                matches = kind in {"House", "Houses", "Villa"} if category == "Houses" else APARTMENT.fullmatch(kind)
                if matches and text(card.select_one("span.location")).startswith("Sofia"):
                    row = parse_rent(card, observed, sale=True)
                    if key in pins:
                        row["lat"], row["lng"] = pins[key]
                        row["geo_source"] = "listing_page"
                    rows.append(row)
            elif not sale and status == "For rent":
                rows.append(parse_rent(card, observed))
            elif status not in ("For rent", "For sale"):
                raise ValueError("unknown listing status")
        counts.append(len(rows) - start)
        if len(seen) == total:
            break
    if len(seen) != total or not rows:
        raise ValueError("incomplete or empty scan")
    if not sale:
        for row in rows:
            enrich(row, fetch(row["url"]))
    return [dict(version="bgproperties_sale-v1" if sale else VERSION, search=catalog + ".html", pages=counts, last_page=len(counts),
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
