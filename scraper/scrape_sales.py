"""Complete Sofia apartment sale catalogues. Never publish partial pages."""
import argparse
import json
import re
import sys
from dataclasses import asdict
from datetime import datetime, timezone
from urllib.parse import urlencode

import httpx
import scrape_address as address
import scrape_bgproperties as bg
import scrape_home2u as home

ADDRESS = address.ROOT + "/sale/sofia/l4451?estateTypes=2,3,4,5,12,17,18"
HOME = home.BASE + "studio-apartments-in-sofia/"
CATEGORIES = {"studio": "Studio", "one-bedroom": "1-bedroom apartment",
              "two-bedroom": "2-bedroom apartment", "multi-room": "Large apartment"}


def scan(source, search, counts, rows, observed):
    if not rows or len({r["offer_id"] for r in rows}) != len(rows):
        raise ValueError("empty or duplicate inventory")
    return [dict(version=source + "_sale-v1", search=search, pages=counts,
                 last_page=len(counts), total=len(rows), observed_at=observed), *rows]


def address_sales(fetch, observed):
    rows, counts = [], []
    # Pages move as the site promotes or inserts offers during a long scan.
    # Require every page, bound drift, and count each portal ID only once.
    seen = {}
    overlap = 0
    for page in range(1, 501):
        # Newest-first can shift almost a whole page as projects are refreshed.
        last, total, items = address.search_page(fetch(f"{ADDRESS}&sort=price&page={page}"), page,
                                                 max_pages=500, max_offers=10000)
        if page == 1:
            initial = total
            tolerance = initial // 100
        if (abs(initial - total) > tolerance or last != (total + 19) // 20
                or len(items) != min(20, total - (page - 1) * 20)):
            raise ValueError("incomplete Address catalogue")
        start = len(rows)
        page_ids = set()
        previous_size = len(seen)
        for item in items:
            key = item["id"]
            if key in page_ids:
                raise ValueError("duplicate within Address page")
            page_ids.add(key)
            if item["operation_id"] != 1 or item["location_id"] != 4451:
                raise ValueError("unexpected Address scope")
            row = None
            if item["is_active"] != 0:
                kind = item["estateTypeLabel"]
                if kind not in ("Гарсониера", "Мезонет", "Ателие") and not kind.endswith(" апартамент"):
                    raise ValueError("unexpected apartment type")
                row = asdict(address.adapt(item, observed, sale=True))
            if key in seen:
                overlap += 1
                if overlap > tolerance:
                    raise ValueError("excessive Address overlap")
                if seen[key] != row:
                    raise ValueError("conflicting Address listing")
                continue
            seen[key] = row
            if row:
                rows.append(address.with_cover(row.copy(), item.get("imageUrl370")))
        if len(seen) == previous_size:
            raise ValueError("repeated Address page")
        counts.append(len(rows) - start)
        if page == 1 or page % 25 == 0:
            print(f"Address page {page}/{last}, {len(rows)} active, {overlap} repeats", file=sys.stderr)
        if page == last:
            break
    if abs(len(seen) - total) > tolerance:
        raise ValueError("incomplete Address inventory")
    return scan("address", ADDRESS, counts, rows, observed)


def home_sales(fetch, observed):
    rows, counts = [], []
    for slug, kind in CATEGORIES.items():
        url = home.BASE + slug + "-apartments-in-sofia/"
        soup = address.document(fetch(url))
        listing = soup.select_one(".js-properties-listing")
        filters = {a["data-filter-type"]: int(a["data-filter-value"])
                   for a in soup.select("[data-filter-type][data-filter-value]")}
        sale = int(listing["data-sales-term-ids"])
        mapping, = [m for m in json.loads(listing["data-url-mappings"]) if m["url"] == url]
        if filters["city"] != 878 or set(mapping["terms"]) != {sale, 878, filters["property_type"]}:
            raise ValueError("unexpected Home2U scope")
        for page in range(1, 101):
            # Use the same public pagination call for page one to avoid stale cached cards.
            query = urlencode({"offer_type": sale, "city": 878, "property_type[]": filters["property_type"],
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
            rows.extend(home.parse_cards(cards, kind, observed, sale=True))
            counts.append(len(rows) - start)
            if page == last:
                break
        if not sum(counts[-last:]):
            raise ValueError("empty Home2U category")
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
            fetch = address.Reader(client, root=root, encoding="iso-8859-1" if root == bg.ROOT else "utf-8").fetch
            now = datetime.now(timezone.utc).isoformat()
            if root == bg.ROOT:
                records = bg.collect(fetch, now, sale=True)
            else:
                records = (address_sales if root == address.ROOT else home_sales)(fetch, now)
            address.emit(records)
    except (ValueError, KeyError, TypeError, AttributeError, ArithmeticError, httpx.HTTPError) as exc:
        reason = str(exc) if type(exc) is ValueError and re.fullmatch(r"[a-zA-Z0-9 -]{1,60}", str(exc)) else type(exc).__name__
        sys.exit(f"{source} failed: {reason}")
