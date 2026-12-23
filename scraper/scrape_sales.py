"""Complete Sofia residential sale catalogues. Never publish partial pages."""
import argparse
import json
import re
import sys
from dataclasses import asdict
from datetime import datetime, timezone
from urllib.parse import urlencode

import httpx
import recovery
import scrape_address as address
import scrape_bgproperties as bg
import scrape_home2u as home

ADDRESS = address.ROOT + "/sale/sofia/l4451?estateTypes=2,3,4,5,12,15,17,18"
HOME = home.BASE + "studio-apartments-in-sofia/"
CATEGORIES = {"studio": "Studio", "one-bedroom": "1-bedroom apartment",
              "two-bedroom": "2-bedroom apartment", "multi-room": "Large apartment", "houses": "Къща"}


def scan(source, search, counts, rows, observed):
    if not rows or len({r["offer_id"] for r in rows}) != len(rows):
        raise ValueError("empty or duplicate inventory")
    return [dict(version=source + "_sale-v1", search=search, pages=counts,
                 last_page=len(counts), total=len(rows), observed_at=observed), *rows]


def address_page(fetch, page, observed):
    url = f"{ADDRESS}&sort=price&page={page}"
    last, total, items = address.search_page(fetch(url), page, max_pages=500, max_offers=10000,
                                               sale_catalogue=True)
    cards = {}
    for item in items:
        key = str(item["id"])
        if key in cards:
            raise ValueError("duplicate within Address page")
        if item["operation_id"] != 1 or item["location_id"] != 4451:
            raise ValueError("unexpected Address scope")
        row = None
        if item["is_active"] != 0:
            kind = item["estateTypeLabel"]
            if kind not in ("Гарсониера", "Мезонет", "Ателие", "Къща/Вила", "Къща") and not kind.endswith(" апартамент"):
                raise ValueError("unexpected Address sale type")
            row = asdict(address.adapt(item, observed, sale=True))
            address.address_photos(row, item)
        cards[key] = row
    return last, total, cards


class Conflict(recovery.Recoverable):
    def __init__(self, key, pages, fields):
        self.pages = pages
        super().__init__(f"conflicting Address listing id={key} pages={pages} fields={fields}")


def address_sales(fetch, observed, cache=None):
    if cache:
        observed = recovery.start(cache, "address")
    pages = {}

    def load(page):
        if page not in pages:
            def read():
                return address_page(fetch, page, observed)
            pages[page] = recovery.checkpoint(cache / str(page), observed, read, fresh=page == 1) if cache else read()
        return pages[page]

    for attempt in range(3):
        try:
            result = assemble_address(load, observed)
            if cache:
                (cache / "address.start").unlink()
            return result
        except Conflict as error:
            print(error, file=sys.stderr)
            for page in error.pages:
                del pages[page]
                if cache:
                    (cache / str(page)).unlink(missing_ok=True)
            if attempt == 2:
                raise
            recovery.progress("recovering")


def assemble_address(load, observed, *, source="address", search=ADDRESS):
    rows, counts = [], []
    seen = {}
    overlap = 0
    for page in range(1, 501):
        last, total, cards = load(page)
        if page == 1:
            initial = total
            tolerance = initial // 100
        if abs(initial - total) > tolerance:
            raise ValueError("incomplete Address catalogue")
        start = len(rows)
        previous_size = len(seen)
        for key, row in cards.items():
            if key in seen:
                overlap += 1
                if overlap > tolerance:
                    raise ValueError("excessive Address overlap")
                first_page, previous = seen[key]
                if previous != row:
                    fields = ["availability"] if not previous or not row else [
                        field for field in previous if field not in ("image_url", "image_urls") and previous[field] != row[field]
                    ]
                    if fields:
                        raise Conflict(key, (first_page, page), fields)
                continue
            seen[key] = page, row
            if row:
                rows.append(row)
        if len(seen) == previous_size:
            raise ValueError("repeated Address page")
        counts.append(len(rows) - start)
        if page == 1 or page % 25 == 0 or page == last:
            recovery.progress("pages", page, last)
            print(f"Address page {page}/{last}, {len(rows)} active, {overlap} repeats", file=sys.stderr)
        if page == last:
            break
    if abs(len(seen) - total) > tolerance:
        raise ValueError("incomplete Address inventory")
    return scan(source, search, counts, rows, observed)


def home_sales(fetch, observed, *, oblast=False):
    rows, counts = [], []
    categories = {"houses": "Къща", "plots-and-lands": "Парцел/Терен"} if oblast else CATEGORIES
    for slug, kind in categories.items():
        url = home.BASE + slug + ("-in-sofia/" if oblast or slug == "houses" else "-apartments-in-sofia/")
        soup = address.document(fetch(url))
        listing = soup.select_one(".js-properties-listing")
        filters = {a["data-filter-type"]: int(a["data-filter-value"])
                   for a in soup.select("[data-filter-type][data-filter-value]")}
        sale = int(listing["data-sales-term-ids"])
        mapping, = [m for m in json.loads(listing["data-url-mappings"]) if m["url"] == url]
        if filters["city"] != 878 or set(mapping["terms"]) != {sale, 878, filters["property_type"]}:
            raise ValueError("unexpected Home2U scope")
        if slug == "houses" and (sale != 907 or filters["property_type"] != 922):
            raise ValueError("unexpected Home2U house filters")
        if oblast:
            if (sale != 907 or filters["property_type"] != {"houses": 922, "plots-and-lands": 925}[slug]
                    or not any(home.text(o) == "Sofiya, province" for o in soup.select('option[value="1096"]'))):
                raise ValueError("unexpected Home2U regional filters")
        for page in range(1, 101):
            # Use the same public pagination call for page one to avoid stale cached cards.
            query = urlencode({"offer_type": sale, "city": 1096 if oblast else 878, "property_type[]": filters["property_type"],
                               "properties_page": page, "listing_type": "cards", "sort": "newest",
                               "post_id": mapping["post_id"], "lang": "en", "action": "filter_properties"})
            result = json.loads(fetch("https://home2u.bg/wp-admin/admin-ajax.php?" + query,
                                      content_type="application/json"))
            if result["success"] is not True:
                raise ValueError("Home2U pagination failed")
            soup = address.document(result["data"]["content_html"])
            cards = soup.select(".js-properties-listing .card-property")
            pages = [int(a["data-page"]) for a in soup.select(".js-pagination-link")]
            current = soup.select_one(".current .js-pagination-link")
            last = max(pages, default=1)
            if page == 1:
                expected = last
            if (not cards or last != expected or last > 100 or
                    (pages and (not current or int(current["data-page"]) != page)) or
                    len(cards) > 16 or (page < last and len(cards) != 16) or (not pages and len(cards) == 16)):
                raise ValueError("incomplete Home2U catalogue")
            start = len(rows)
            rows.extend(home.parse_cards(cards, kind, observed, sale=True, region="Sofiya, province" if oblast else "Sofia"))
            counts.append(len(rows) - start)
            if page == last:
                break
        if not sum(counts[-last:]):
            raise ValueError("empty Home2U category")
    if oblast:
        return scan("home2u_oblast", "https://home2u.bg/en/?offer_type=907&city=1096&property_type=922,925", counts, rows, observed)
    return scan("home2u", HOME, counts, rows, observed)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--live", action="store_true", required=True)
    parser.add_argument("source", choices=["address_sale", "bgproperties_sale", "home2u_sale"])
    source = parser.parse_args().source
    root = {"address_sale": address.ROOT, "bgproperties_sale": bg.ROOT, "home2u_sale": "https://home2u.bg"}[source]
    try:
        with httpx.Client(headers={"User-Agent": address.AGENT, "Accept-Language": "bg" if root == address.ROOT else "en"},
                          timeout=30, trust_env=False) as client:
            def run(cache):
                reader = address.Reader(client, sales=True)
                return address_sales(reader.fetch, datetime.now(timezone.utc).isoformat(), cache)

            now = datetime.now(timezone.utc).isoformat()
            if root == address.ROOT:
                records = recovery.collect(run, source)
            else:
                encoding = "iso-8859-1" if root == bg.ROOT else "utf-8"
                fetch = address.Reader(client, root=root, encoding=encoding).fetch
                records = bg.collect(fetch, now, sale=True) if root == bg.ROOT else home_sales(fetch, now)
            address.emit(records)
    except (ValueError, KeyError, TypeError, AttributeError, ArithmeticError, httpx.HTTPError) as exc:
        reason = str(exc) if type(exc) is ValueError and re.fullmatch(r"[a-zA-Z0-9 -]{1,60}", str(exc)) else type(exc).__name__
        sys.exit(f"{source} failed: {reason}")
