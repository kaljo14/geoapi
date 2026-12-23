#!/usr/bin/env python3
"""Read Address.bg public pages and emit a complete v1 scan as JSON Lines."""
import argparse
import hashlib
from pathlib import Path
from dataclasses import asdict, dataclass
from datetime import datetime, timezone
from decimal import Decimal, InvalidOperation
from email.utils import parsedate_to_datetime
import json
import os
import random
import re
import sys
import time
from urllib.parse import urljoin, urlsplit
from urllib.robotparser import RobotFileParser

import httpx
import recovery
from bs4 import BeautifulSoup

ROOT = "https://address.bg"
SEARCH = ROOT + "/rent/sofia/l4451?estateTypes=16,6,1,13,20,28,29,26,22,19,21,25"
AGENT = "GeoPulseCollector/1.0"
VERSION = "address-v1"
MAX_PAGES = 100
MAX_OFFERS = 2000


@dataclass(frozen=True)
class Observation:
    offer_id: int
    url: str
    property_type: str
    neighborhood: str | None
    area_sqm: str
    price_eur: str | None
    lat: float | None
    lng: float | None
    geo_source: str
    floor: int | None
    scraped_at: str
    transaction: str = "rent"
    period: str = "month"
    currency: str = "EUR"
    vat: str = "unknown"


def amount(value):
    try:
        n = Decimal(str(value))
    except InvalidOperation:
        raise ValueError("invalid number") from None
    if not n.is_finite() or not 0 < n < 10**10 or n != n.quantize(Decimal(".01")):
        raise ValueError("invalid amount")
    return format(n, ".2f")


def label(value):
    if not isinstance(value, str) or not 0 < len(value.strip()) <= 160:
        raise ValueError("invalid label")
    return " ".join(value.split())


def coordinates(lat, lng, *, oblast=False):
    if lat in (None, "", "null") and lng in (None, "", "null"):
        return None, None
    if lat is None or lng is None:
        raise ValueError("partial coordinates")
    lat, lng = float(lat), float(lng)
    if not (42 <= lat <= 43.3 and 22.4 <= lng <= 24.5 if oblast else 42.45 <= lat <= 42.95 and 23 <= lng <= 23.65):
        raise ValueError("coordinates outside Sofia")
    return lat, lng


def listing_url(raw):
    if not isinstance(raw, str) or not raw or any(c.isspace() or c == "\\" for c in raw):
        raise ValueError("invalid URL")
    url = urlsplit(urljoin(ROOT, raw))
    if url.scheme != "https" or url.netloc != "address.bg" or not re.fullmatch(r"/[\w-]*offer[0-9]+/?", url.path):
        raise ValueError("unexpected listing URL")
    return ROOT + url.path


def adapt(item, observed, detail=None, *, sale=False, oblast=False):
    """Pure conversion. Reject a bad row instead of silently shrinking a scan."""
    key = item["id"]
    if type(key) is not int or not 0 < key < 2**63:
        raise ValueError("invalid offer ID")
    quarter = ((item.get("quarter") or {}).get("translated") or {}).get("name")
    in_scope = sale and item["region_id"] == 22 if oblast else item["location_id"] == 4451
    if not in_scope or item["operation_id"] != (1 if sale else 2) or item["is_active"] != 1:
        raise ValueError("unexpected listing scope")
    if item["price_hidden"] not in (0, 1):
        raise ValueError("unknown price visibility")
    if item["currency"] not in ("EUR", "€") or (item.get("period") is not None if sale else item.get("period", "month") != "month"):
        raise ValueError("unexpected price units")
    try:
        lat, lng = coordinates(item.get("latitude"), item.get("longitude"), oblast=oblast)
    except (ValueError, TypeError):
        if not sale:
            raise
        # The portal's city ID is authoritative. Never place an invalid or partial pin.
        lat, lng = None, None
    source = "search_api" if lat is not None else "none"
    floor = None
    if detail is not None:
        dlat, dlng, floor = detail
        if lat is None and dlat is not None:
            lat, lng = coordinates(dlat, dlng)
            source = "listing_page"
    if oblast:
        quarter = label(item["location"]["translated"]["name"])
    return Observation(key, listing_url(item["url"]), label(item["estateTypeLabel"]),
                       label(quarter) if quarter else None, amount(item["square"]),
                       None if item["price_hidden"] or item["price"] is None or (sale and item["price"] == 0) else amount(item["price"]),
                       lat, lng, source, floor, observed, transaction="sale" if sale else "rent", period="total" if sale else "month")


def with_photos(row, urls):
    photos = list(dict.fromkeys(url for url in urls if isinstance(url, str)
                                and url.startswith("https://") and len(url) <= 2048))
    if photos:
        row["image_url"] = photos[0]
        row["image_urls"] = photos
    return row


def address_photos(row, item):
    extra = item.get("restOfTheImagesURLs370")
    return with_photos(row, [item.get("imageUrl370"), *(extra if isinstance(extra, list) else [])])


def card_photos(card, selector):
    for image in card.select(selector):
        for attr in ("data-lazy-src", "data-src", "src"):
            value = image.get(attr)
            if isinstance(value, str) and value.startswith("https://"):
                yield value
                break


def address_gallery(doc, key):
    pattern = rf"https://address\.bg/storage/uploads/offers/\d+/{key}/1000x666/"
    return [a["href"] for a in doc.select("a.image[href]") if re.match(pattern, a["href"])]


def bg_gallery(doc):
    return [a["href"].split("#")[0] for a in doc.select('.property-gallery [data-icon-type="image"][href]')
            if a["href"].startswith("https://static.bulgarianproperties.com/property-images/")]


def imoti_gallery(doc):
    return [urljoin("https://imoti.bg/", a["href"]) for a in doc.select('a[data-fancybox="gallery"][href]')
            if urljoin("https://imoti.bg/", a["href"]).startswith("https://imoti.bg/assets/offers/large/")]


def document(html):
    # Normal listing pages also load Cloudflare's background JS detection script.
    soup = BeautifulSoup(html, "lxml")
    title = soup.title.get_text(strip=True) if soup.title else ""
    if soup.select_one("#challenge-form, #cf-challenge-running") or re.match(
            r"just a moment|access denied|captcha|attention required", title, re.I):
        raise ValueError("challenge page")
    return soup


def search_page(html, page, *, max_pages=MAX_PAGES, max_offers=MAX_OFFERS, sale_catalogue=False):
    nodes = document(html).find_all(attrs={":offers-object": True})
    if len(nodes) != 1:
        raise ValueError("missing or ambiguous search data")
    payload = json.loads(nodes[0][":offers-object"], parse_float=Decimal)
    current, last, total = (payload[k] for k in ("current_page", "last_page", "total"))
    rows = payload["data"]
    if (any(type(x) is not int for x in (current, last, total))
            or current != page or not page <= last <= max_pages
            or not isinstance(rows, list) or not 0 < len(rows) <= total <= max_offers):
        raise ValueError("invalid page coverage")
    if sale_catalogue:
        size = payload.get("per_page", 20)
        if (type(size) is not int or size < 1 or last != (total + size - 1) // size
                or len(rows) != min(size, total - (page - 1) * size)):
            raise ValueError(f"incomplete Address catalogue page={page} size={size} rows={len(rows)} total={total}")
    return last, total, rows


def detail_page(html, url, photos=None):
    soup = document(html)
    canonical = soup.find("link", rel="canonical")
    if canonical and listing_url(canonical["href"]) != url:
        raise ValueError("wrong detail page")
    pin = soup.find("map-offer")
    if not pin and not (canonical and soup.find("h1")):
        raise ValueError("unrecognized detail page")
    if photos is not None:
        photos.extend(address_gallery(soup, re.search(r"offer(\d+)/?$", url)[1]))
    coords = coordinates(pin[":lat"], pin[":lng"]) if pin else (None, None)
    floor = None
    tag = soup.find(string=re.compile(r"^\s*Етаж\s*:?\s*$", re.I))
    value = tag.find_next_sibling("span") or tag.parent.find_next_sibling() if tag else None
    if value:
        raw = value.get_text(strip=True).lower()
        if raw in ("партер", "сутерен", "мазе"):
            floor = 0 if raw == "партер" else -1
        elif match := re.match(r"-?\d+", raw):
            floor = int(match[0])
    return coords[0], coords[1], floor


def retry_delay(header, attempt):
    delay = 2**attempt + random.random()
    if header:
        try:
            seconds = int(header) if header.isdigit() else parsedate_to_datetime(header).timestamp() - time.time()
        except (ValueError, TypeError, OverflowError):
            raise ValueError("invalid Retry-After") from None
        delay = max(delay, seconds)
    if delay > 120:
        raise ValueError("retry deferred")
    return delay


class Reader:
    def __init__(self, client, sleep=time.sleep, *, root=ROOT, encoding="utf-8", sales=False):
        self.delays = (5, 15, 30, 60, 120) if sales else (1, 2)
        self.root, self.encoding = root, encoding
        self.client, self.sleep = client, sleep
        self.rules = RobotFileParser()
        self.interval = 2
        rules = self.fetch(self.root + "/robots.txt", robots=True)
        # RobotFileParser uses first match. Honor Home2U's more specific public pagination rule.
        if root == "https://home2u.bg":
            rules = rules.replace("Disallow: /wp-admin/\nAllow: /wp-admin/admin-ajax.php\n",
                                  "Allow: /wp-admin/admin-ajax.php\nDisallow: /wp-admin/\n")
        self.rules.parse(rules.splitlines())
        self.interval = max(self.interval, self.rules.crawl_delay(AGENT) or 0)

    def fetch(self, url, robots=False, *, content_type="text/html"):
        if not url.startswith(self.root + "/") or (not robots and not self.rules.can_fetch(AGENT, url)):
            raise ValueError("access denied by policy")
        for attempt in range(len(self.delays) + 1):
            if not robots or attempt:
                self.sleep(self.interval)
            retry = None
            try:
                with self.client.stream("GET", url) as response:
                    if response.headers.get("cf-mitigated") == "challenge":
                        raise ValueError("challenge page")
                    if response.status_code in (429, 500, 502, 503, 504):
                        reason = f"HTTP {response.status_code}"
                        retry = response.headers.get("retry-after")
                    else:
                        if response.status_code != 200:
                            raise ValueError(f"HTTP {response.status_code}")
                        mime = "text/plain" if robots else content_type
                        if response.headers.get("content-type", "").split(";")[0].lower() != mime:
                            raise ValueError("unexpected content type")
                        body = bytearray()
                        for chunk in response.iter_bytes(65536):
                            body.extend(chunk)
                            if len(body) > 8_000_000:
                                raise ValueError("page too large")
                        return body.decode("utf-8" if robots else self.encoding)
            except httpx.TransportError as error:
                reason = type(error).__name__
            print(f"GET {url} attempt={attempt + 1} error={reason}", file=sys.stderr)
            if attempt < len(self.delays):
                if len(self.delays) > 2:
                    recovery.progress("retrying", attempt + 1, len(self.delays))
                delay = retry_delay(retry, attempt)
                self.sleep(max(delay, self.delays[attempt] + random.random()))
        raise recovery.Recoverable(f"fetch retries exhausted {url} {reason}")


def enrich_floor(row, item, fetch, cache, photos=None):
    # Search pins carry no floor. Keep the search record on optional detail
    # failure, and never replace its original coordinates with a second pin.
    identity = json.dumps([row.url, row.offer_id, row.area_sqm, row.property_type,
                           row.neighborhood, row.lat, row.lng, item.get("updated_at")])
    path = cache / hashlib.sha256(identity.encode()).hexdigest()
    try:
        if path.is_file() and time.time() - path.stat().st_mtime < 86400:
            cached = json.loads(path.read_text())
            if isinstance(cached, dict):
                if photos is not None:
                    photos.extend(cached["photos"])
                return adapt(item, row.scraped_at, (None, None, cached["floor"]))
        detail = detail_page(fetch(row.url), row.url, photos)
        if detail[2] is not None and not -100 <= detail[2] <= 500:
            return row
        cache.mkdir(parents=True, exist_ok=True, mode=0o700)
        path.write_text(json.dumps({"floor": detail[2], "photos": photos or []}))
        return adapt(item, row.scraped_at, detail)
    except (OSError, ValueError, KeyError, TypeError, AttributeError, ArithmeticError, httpx.HTTPError):
        return row


def collect(fetch, observed, floor_cache=None):
    offers = {}
    coverage = []
    page = 1
    while True:
        last, total, rows = search_page(fetch(f"{SEARCH}&page={page}"), page)
        if page == 1:
            expected = last, total
        elif expected != (last, total):
            raise ValueError("pagination changed")
        coverage.append(len(rows))
        for item in rows:
            row = adapt(item, observed)
            if row.offer_id in offers:
                raise ValueError("duplicate offer")
            offers[row.offer_id] = (item, row)
        if page == last:
            break
        page += 1
    if len(offers) != total:
        raise ValueError("incomplete search")
    records = []
    for item, row in offers.values():
        photos = []
        if row.lat is None:
            row = adapt(item, observed, detail_page(fetch(row.url), row.url, photos))
        elif floor_cache is not None:
            row = enrich_floor(row, item, fetch, floor_cache, photos)
        records.append(with_photos(asdict(row), photos) if photos else address_photos(asdict(row), item))
    return [dict(version=VERSION, search=SEARCH, pages=coverage, last_page=last,
                 total=total, observed_at=observed), *records]


def emit(scan):
    for record in scan:
        print(json.dumps(record, ensure_ascii=False, allow_nan=False))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--live", action="store_true", required=True,
                        help="fetch public pages after checking permission")
    parser.parse_args()
    try:
        with httpx.Client(headers={"User-Agent": AGENT, "Accept-Language": "bg"},
                          timeout=20, follow_redirects=False, trust_env=False) as client:
            home = os.environ.get("HOME")
            cache = Path(home) / ".cache" / "geopulse-address-floors" if home and Path(home).is_absolute() else None
            emit(collect(Reader(client).fetch, datetime.now(timezone.utc).isoformat(), cache))
    except (ValueError, KeyError, TypeError, AttributeError, ArithmeticError, httpx.HTTPError) as exc:
        # Do not log a value copied from a page, including failed number conversions.
        reason = str(exc) if type(exc) is ValueError and re.fullmatch(r"[a-zA-Z0-9 -]{1,60}", str(exc)) else "invalid response"
        sys.exit(f"Address.bg scan failed: {reason}")
