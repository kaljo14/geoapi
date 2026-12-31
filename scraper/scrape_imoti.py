"""Complete Imoti.bg Sofia commercial rentals and residential sales."""
import argparse
from collections import defaultdict
from dataclasses import asdict
from datetime import datetime, timezone
from decimal import Decimal
import re
import sys
import unicodedata
from urllib.parse import unquote, urljoin

import httpx
import scrape_address as common
from listing_fields import floor_value

ROOT = "https://imoti.bg"
RENT = ROOT + "/наеми/di:софия"
SALE = ROOT + "/продажби/di:софия"
COMMERCIAL = {"Магазин", "Офис", "Търговско помещение", "Заведение", "Склад"}
APARTMENTS = {"Едностаен апартамент", "Двустаен апартамент", "Тристаен апартамент",
              "Четиристаен апартамент", "Многостаен", "Мезонет", "Ателие, Студио, Таван"}


def text(node):
    return common.label(unicodedata.normalize("NFKC", node.get_text(" ", strip=True)))


def number(value, suffix):
    match = re.fullmatch(r"([0-9]+(?: [0-9]{3})*(?:[.,][0-9]{1,2})?) " + re.escape(suffix), value)
    if not match:
        raise ValueError("unexpected Imoti unit")
    return common.amount(match[1].replace(" ", "").replace(",", "."))


def card_data(card, sale, observed, *, oblast=False):
    title = card.select_one('[data-mh="offer_title"]')
    kind = text(title)
    city, district = text(card.select_one(".btext")).split(", ", 1)
    slug = "софия-област" if oblast else "софия"
    url = unquote(title["href"]).removesuffix("/di:" + slug)
    prefix = (SALE if sale else RENT).removesuffix("di:софия")
    match = re.fullmatch(re.escape(prefix) + r"[\w-]+/" + slug + r"/[\w-]+-([1-9][0-9]*)\.htm", url)
    if city != ("София област" if oblast else "София") or not match:
        raise ValueError("wrong Imoti scope")
    houses = {"Къща", "Вила", "Етаж от къща"}
    allowed = APARTMENTS | houses if sale else COMMERCIAL
    if oblast:
        allowed = houses | {"Парцел", "Нива", "Земеделска земя"}
    if kind not in allowed:
        return int(match[1]), None
    area = number(text(card.select_one('[title="площ"]').parent), "кв.м.")
    price = number(text(card.select_one(".product-classic-price")), "EUR" if sale else r"EUR\месец")
    row = asdict(common.Observation(int(match[1]), url, kind, district, area, price,
                                   None, None, "none", None, observed,
                                   "sale" if sale else "rent", "total" if sale else "month"))
    common.with_photos(row, (urljoin(ROOT, img.get("data-src") or img.get("src", ""))
                             for img in card.select(".owl-carousel img")))
    return row["offer_id"], row


def enrich(row, html):
    doc = common.document(html)
    heading = text(doc.select_one("h2.breadcrumbs-custom-title2"))
    if not heading.startswith(f"ID: {row['offer_id']} "):
        raise ValueError("wrong Imoti detail")
    fields = defaultdict(list)
    for tr in doc.select("tr.list-terms-inline"):
        if not common.primary_field(tr):
            continue
        k, v = tr.select("td")
        fields[text(k)].append(v.get_text(" ", strip=True) if common.whole_field(tr) else "")
    if fields["Населено място"] != ["София"]:
        raise ValueError("wrong Imoti city")
    common.with_photos(row, common.imoti_gallery(doc))
    levels = fields["Етаж"]
    row["floor"] = floor_value(levels[0]) if len(levels) == 1 else None
    if levels and (row["floor"] is None or not re.fullmatch(
            r"(?:партер|-?[0-9]{1,2})(?: от [1-9][0-9]*)?", levels[0].strip(), re.I)):
        # Never let an ambiguous field collapse two different units. Also
        # keep newly understood labels out of the legacy fuzzy merge.
        return None
    description = doc.select_one(".tdescription")
    if description and common.whole_field(description):
        words = re.findall(r"\w+", unicodedata.normalize("NFKC", description.get_text(" ")).casefold())
        if len(words) >= 20:
            return set(zip(words, words[1:], words[2:]))
    return None


def same_text(left, right, floor):
    if not left or not right:
        return False
    if left == right:
        return True
    # Reworded ads need both a known floor and many shared three-word phrases.
    shared = len(left & right)
    return floor is not None and shared >= 40 and shared >= .35 * max(len(left), len(right))


def clean(rows, fetch, sale):
    # A building can have several identical units. Require independent text
    # evidence, and never merge different known floors or credible prices.
    groups = defaultdict(list)
    for row in rows:
        key = (row["neighborhood"].casefold(), row["property_type"], row["area_sqm"])
        if Decimal(row["price_eur"]) < Decimal(row["area_sqm"]) * (100 if sale else 1):
            print("Imoti suspect price", row["offer_id"], row["price_eur"], file=sys.stderr)
            row["price_eur"] = None
        groups[key].append(row)
    kept = set()
    for group in groups.values():
        if len(group) == 1:
            kept.add(group[0]["offer_id"])
            continue
        representatives = []
        for row in sorted(group, key=lambda item: (item["price_eur"] is None, item["offer_id"])):
            phrases = enrich(row, fetch(row["url"]))
            for other, signature in representatives:
                if (row["floor"] == other["floor"] and same_text(phrases, signature, row["floor"])
                        and (row["price_eur"] is None or row["price_eur"] == other["price_eur"])):
                    print("Imoti duplicate", row["offer_id"], "kept", other["offer_id"], file=sys.stderr)
                    break
            else:
                representatives.append((row, phrases))
                kept.add(row["offer_id"])
        if len(representatives) > 1:
            print("Imoti review", *(r["offer_id"] for r, _ in representatives), file=sys.stderr)
    return kept


def collect(fetch, observed, sale=False):
    search = SALE if sale else RENT
    pages, seen = [], {}
    for page in range(1, 101):
        doc = common.document(fetch(search if page == 1 else f"{search}/page:{page}"))
        total = int(text(doc.select_one(".tag-inline > span")))
        pagination = doc.select_one("#pagination")
        cards = doc.select(".products-container article.product-classic")
        if page == 1:
            expected, last = total, (total + 11) // 12
        if (total != expected or not 1 <= last <= 100 or pagination["data-url"] != search
                or [int(o["value"]) for o in pagination.select("option")] != list(range(1, last + 1))
                or [int(o["value"]) for o in pagination.select("[selected]")] != [page]
                or len(cards) != min(12, total - (page - 1) * 12)):
            raise ValueError("incomplete Imoti catalogue")
        before = len(seen)
        ids = []
        for card in cards:
            key, row = card_data(card, sale, observed)
            if key in seen:
                if seen[key] != row:
                    raise ValueError("conflicting Imoti repeat")
                print("Imoti repeat", key, file=sys.stderr)
                continue
            seen[key] = row
            if row:
                ids.append(key)
        if len(seen) == before:
            raise ValueError("repeated Imoti page")
        pages.append(ids)
        if page == last:
            break
    kept = clean([r for r in seen.values() if r], fetch, sale)
    if not kept:
        raise ValueError("empty Imoti inventory")
    counts = [sum(key in kept for key in ids) for ids in pages]
    return [dict(version="imoti_sale-v1" if sale else "imoti-v1", search=search, pages=counts,
                 last_page=last, total=len(kept), observed_at=observed),
            *(seen[key] for ids in pages for key in ids if key in kept)]


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--live", action="store_true", required=True)
    parser.add_argument("--sale", action="store_true")
    args = parser.parse_args()
    with httpx.Client(headers={"User-Agent": common.AGENT, "Accept-Language": "bg"},
                      timeout=30, trust_env=False) as client:
        reader = common.Reader(client, root=ROOT)
        common.emit(collect(reader.fetch, datetime.now(timezone.utc).isoformat(), args.sale))
