"""Public Imot.bg Sofia listings. The similarly named imoti.bg is a different portal."""
import argparse
import hashlib
import os
from pathlib import Path
import re
import sys
from dataclasses import asdict
from datetime import datetime, timezone
from decimal import Decimal
from enum import IntEnum
from urllib.parse import urlencode, urlsplit

import httpx
import recovery
from lxml import html
import scrape_address as common
from commercial_detail import identity as commercial_identity, whole
from listing_fields import floor_value, vat_value

ROOT = "https://www.imot.bg"
SALE = ROOT + "/obiavi/prodazhbi/grad-sofiya"
OBLAST = ROOT + "/obiavi/prodazhbi/oblast-sofiya"
REGIONAL_TYPES = {"Къща", "Вила", "Етаж от къща", "Парцел/Терен", "Земеделска земя"}
RENT = ROOT + "/obiavi/naemi/grad-sofiya"


def text(node):
    return " ".join(node.text_content().split())


def index(body, base):
    doc = html.fromstring(body)
    districts = {}
    for a in doc.xpath('//a[@href]'):
        path = a.get('href').removeprefix('//www.imot.bg/')
        if not path.startswith(base[len(ROOT)+1:] + '/'):
            continue
        slug = path.split('/')[-1]
        if not re.fullmatch('[a-z0-9-]+', slug) or slug.startswith('p-'):
            continue
        if a.find('n') is not None:
            districts[slug] = int(text(a.find('n')).strip('()'))
    if len(districts) < 100 or any(count < 1 for count in districts.values()):
        raise ValueError("incomplete Imot district index")
    return districts


_LEVEL = re.compile(
    r"(?:-?[0-9]{1,2}-(?:ви|ри|ти|ми|и) ет\.(?: от [1-9][0-9]{0,2})?"
    r"|(?:партер|сутерен) от [1-9][0-9]{0,2})", re.I)
_LOCATION = re.compile(r'(?:ул|бул|пл|бл)\.\s*[а-яa-z0-9 .„“”"\-]{1,65}', re.I)


def commercial_floor(details):
    """Only the fixed card slots before the description, never an arbitrary mention."""
    parts = details.split(", ", 4)
    if not re.fullmatch(r"[0-9]+(?:[.,][0-9]+)?\s*кв\.м", parts[0]):
        return None
    fields = parts[1:]
    if fields and _LOCATION.fullmatch(fields[0]):
        fields = fields[1:]
    if not fields or not _LEVEL.fullmatch(fields[0]):
        return None
    if len(fields) > 1 and re.match(
            r"(?:(?:и|или|\+)\s+)?(?:партер|сутерен|полусутерен|мазе|(?:[0-9]+|две|три|четири) "
            r"(?:нива|етажа)|(?:-?[0-9]+(?:-[а-я]+)?|първи|втори|трети) ет(?:аж|\.)|второ ниво)",
            fields[1], re.I):
        return None
    return floor_value(fields[0])


def card(node, *, oblast=False):
    a, = node.xpath('.//a[contains(@class,"title")]/location/..')
    price, = node.xpath('.//div[starts-with(@class,"price")]')
    info, = node.xpath('.//div[@class="info"]')
    details = text(info).split('тел.:')[0].strip(' ,')
    words = re.findall(r'\w+', details.casefold())
    signature = hashlib.sha256(' '.join(words).encode()).hexdigest() if len(set(words)) >= 17 else None
    size = re.match(r'^(\d+(?:[.,]\d+)?)\s*кв\.м', details)
    area = size[1] if size else None
    if oblast and a.text.strip() == "Продава ЗЕМЕДЕЛСКА ЗЕМЯ" and not area:
        decares = re.search(r"(?:^|, )(\d+(?:[.,]\d+)?) дка\b", details[:85])
        if decares:
            area = str(Decimal(decares[1].replace(",", ".")) * 1000)
    floor = re.search(r', (-?\d{1,2})-[а-я]+ ет\.', details[:85])
    level = int(floor[1]) if floor else None
    if commercial_identity("https:" + a.get("href", "")):
        saved = level
        level = commercial_floor(details) if whole(info) else None
        # A newly readable level may improve coverage but must never
        # make two previously distinct ads eligible for repost grouping.
        if level != saved:
            signature = None
    photos = node.xpath('.//img[@class="pic" or ancestor::div[@class="photo"]]/@src | .//div[@class="photo"]//img/@data-src')
    return dict(code=node.get('id')[3:], url=a.get('href'), title=a.text.strip(),
                district=text(a.find('location')), price=text(price), area=area,
                floor=level, photos=photos,
                signature=signature)


class CatalogueMoved(recovery.Recoverable):
    """The portal changed while a district was being read."""


class RentalCountMismatch(CatalogueMoved):
    """A valid rental result range disagrees with the visible cards."""

    def __init__(self, message, total, rows):
        super().__init__(message)
        self.total = total
        self.visible = {row['code'] for row in rows}


class Failure(IntEnum):
    """Fixed process exit codes consumed only by the city Imot collector."""

    ACCESS = 40
    THROTTLED = 41
    FETCH = 42
    MOVED = 43
    COVERAGE = 44
    PRICE = 45
    SCOPE = 46
    FORMAT = 47


def failure_code(error):
    # Never use a URL, page fragment or listing identifier as a run status.
    message = str(error)
    if isinstance(error, CatalogueMoved):
        return Failure.MOVED
    if message in ("challenge page", "access denied by policy", "HTTP 401", "HTTP 403"):
        return Failure.ACCESS
    if message == "HTTP 429" or (isinstance(error, recovery.Recoverable) and message.endswith(" HTTP 429")):
        return Failure.THROTTLED
    if isinstance(error, (httpx.HTTPError, recovery.Recoverable)) or message.startswith(
            ("HTTP ", "retry deferred", "invalid Retry-After")):
        return Failure.FETCH
    if message.startswith("unknown Imot price "):
        return Failure.PRICE
    if message.startswith(("wrong Imot canonical ", "wrong Imot listing scope ", "wrong Imot area range ",
                           "missing Imot area filter")):
        return Failure.SCOPE
    if message.startswith(("incomplete Imot ", "Imot district ", "conflicting Imot ID ", "wrong Imot card count ",
                           "unresolved Imot cap ", "empty Imot district ", "truncated Imot page ", "repeated Imot page ")):
        return Failure.COVERAGE
    return Failure.FORMAT


def page_data(body, url):
    doc = html.fromstring(body)
    lines = doc.xpath('//*[@class="SearchInfoLine"]')
    if not lines:
        raise ValueError(f"missing Imot search result {url}")
    line = text(lines[0])
    nodes = doc.xpath('//div[starts-with(@id,"ida") and contains(@class,"item")]')
    if line.startswith("Няма намерени обяви") and not nodes:
        return 0, []
    path = urlsplit(url).path
    if '?' in url:
        params = text(doc.get_element_by_id('paramsFromSearchText'))
        if 'Квадратура:' not in params:
            raise ValueError('missing Imot area filter')
    elif doc.xpath('//link[@rel="canonical"]/@href') != [url]:
        raise ValueError(f'wrong Imot canonical {url}')
    match = re.match(r'(\d+) - (\d+) от общо (\d+)(\+?) обяв', line)
    n = int(path.rsplit('/p-', 1)[1]) if '/p-' in path else 1
    if not match or int(match[1]) != 40*(n-1)+1 or int(match[2]) != min(40*n, int(match[3])):
        raise ValueError(f"wrong Imot page {url}: {line[:64]}")
    expected = int(match[2]) - int(match[1]) + 1
    total = None if match[4] else int(match[3])
    rows = [card(node, oblast=url.startswith(OBLAST + "/")) for node in nodes]
    if expected <= 0 or len(rows) != expected:
        message = f"wrong Imot card count {url}: expected {expected}, got {len(rows)}, total {match[3]}{match[4]}"
        if url.startswith(RENT + "/") and expected > 0 and rows and total is not None and '?' not in url:
            raise RentalCountMismatch(message, total, rows)
        raise ValueError(message)
    return total, rows


def district_pages(load, url, low=0, high=None):
    """Split capped searches on inclusive area bounds so fractional sizes aren't lost."""
    bounds = {}
    if low:
        bounds['kv_min'] = low
    if high:
        bounds['kv_max'] = high
    query = '?' + urlencode(bounds) if bounds else ''
    total, rows = load(url + query)
    if total is None:
        pivot = (low + high) // 2 if high else (80 if not low else low * 2)
        if pivot <= low or pivot > 1000000:
            raise ValueError(f"unresolved Imot cap {url}{query}")
        pending = {item['code'] for item in rows}
        for lower, upper in ((low, pivot), (pivot, high)):
            for batch in district_pages(load, url, lower, upper):
                pending.difference_update(item['code'] for item in batch)
                yield batch
        if pending:
            raise CatalogueMoved(f"Imot split lost {len(pending)} IDs {url}")
        return
    if total == 0:
        if not bounds:
            raise ValueError(f"empty Imot district {url}")
        return
    seen = set()
    for page in range(1, (total + 39) // 40 + 1):
        if page > 1:
            try:
                reported, rows = load(f"{url}/p-{page}{query}")
            except RentalCountMismatch as error:
                if error.total != total:
                    raise CatalogueMoved(f"Imot total changed {url}") from error
                error.visible.update(seen)
                raise
            if reported != total:
                raise CatalogueMoved(f"Imot total changed {url}")
        if len(rows) != min(40, total - 40*(page-1)):
            raise ValueError(f"truncated Imot page {url}")
        codes = {item['code'] for item in rows}
        if codes <= seen:
            raise ValueError(f"repeated Imot page {url}")
        seen.update(codes)
        if min(40 * page, total) - len(seen) > max(1, total // 100):
            raise CatalogueMoved(f"excessive Imot page overlap {url}")
        for item in rows:
            if bounds and (not item['area'] or not low <= Decimal(item['area'].replace(',', '.')) <= (high or 10**10)):
                raise ValueError(f"wrong Imot area range {url}")
        yield rows


TYPES = {'1-СТАЕН': 'Едностаен апартамент', '2-СТАЕН': 'Двустаен апартамент',
         '3-СТАЕН': 'Тристаен апартамент', '4-СТАЕН': 'Четиристаен апартамент',
         'ПАРЦЕЛ': 'Парцел/Терен', 'ТЪРГОВСКО ПОМЕЩЕНИЕ': 'Търговско помещение'}
PHOTO = re.compile(r'//(?:imotstatic[1-4]|cdn3)\.focus\.bg/imot/photosimotbg/[12]/[0-9]+/[a-zA-Z0-9_-]+\.(?:jpe?g|png|webp)')


def adapt(item, observed, sale, *, oblast=False):
    code = item['code']
    operation, slug, prefix = ('1', 'prodava', 'Продава ') if sale else ('2', 'dava-pod-naem', 'Дава под наем ')
    region = 'oblast-sofiya' if oblast else 'grad-sofiya'
    location = item['district']
    in_scope = location.endswith(', област София') if oblast else location.startswith('град София, ')
    if (not re.fullmatch(operation + r'[a-z][0-9]{15}', code)
            or not re.fullmatch(r'//www\.imot\.bg/obiava-' + code + '-' + slug + r'-[a-z0-9-]+-' + region + r'(?:-[a-z0-9-]+)?', item['url'])
            or not item['title'].startswith(prefix) or not in_scope):
        raise ValueError(f"wrong Imot listing scope {code}")
    district = common.label(location.removesuffix(', област София') if oblast else location.removeprefix('град София, '))
    kind = common.label(item['title'].removeprefix(prefix))
    kind = TYPES.get(kind, kind.capitalize())
    value = item['price']
    vat = 'unknown'
    if m := re.fullmatch(r'(Цена при запитване|[0-9 ,.]+ [€$]) (.+)', value):
        treatment = vat_value(m[2])
        if treatment:
            value = m[1]
            # v1 cannot express "VAT not charged". Detail evidence can.
            if treatment in ('included', 'excluded'):
                vat = treatment
    price = usd = None
    if value != 'Цена при запитване':
        match = re.fullmatch(r'([0-9]+(?: [0-9]{3})*(?:[.,][0-9]{1,2})?) ([€$])', value)
        if not match:
            raise ValueError(f"unknown Imot price {code}")
        raw = match[1].replace(' ', '').replace(',', '.')
        if Decimal(raw) > 0:
            if match[2] == '$':
                usd = common.amount(raw)
            else:
                price = common.amount(raw)
    area = common.amount(item['area'].replace(',', '.')) if item['area'] and item['area'] != '0' else ''
    row = asdict(common.Observation(int(code[2:]), "https:" + item['url'], kind, district,
                                   area, price, None, None, 'none', item['floor'], observed,
                                   'sale' if sale else 'rent', 'total' if sale else 'month', vat=vat))
    if usd:
        row['price_usd'] = usd
        row['currency'] = 'USD'
    photos = item.get('photos', [item.get('photo', '')])  # Older recovery checkpoints.
    return common.with_photos(row, ('https:' + url for url in photos if PHOTO.fullmatch(url)))


def recover_rental(load, url, mismatch):
    # A consistently broken page cannot be trusted, even within the district's
    # usual drift tolerance. Reconstruct the entire district independently.
    print(f"Imot checking rental area ranges: {mismatch}", file=sys.stderr)

    def bounded(part):
        total, rows = load(part)
        # A subset of an uncapped district cannot legitimately hit a cap.
        if total is None or total > mismatch.total:
            raise CatalogueMoved(f"Imot rental split exceeds district total {part}")
        return total, rows

    batches = []
    codes = set()
    for low, high in ((0, 80), (80, None)):
        subset = set()
        for batch in district_pages(bounded, url, low, high):
            ids = {row['code'] for row in batch}
            if len(ids) != len(batch) or not ids.isdisjoint(subset):
                raise CatalogueMoved(f"duplicate Imot rental ID within area range {url}")
            subset.update(ids)
            batches.append(batch)
        codes.update(subset)
    missing = mismatch.visible - codes
    if len(codes) != mismatch.total or missing:
        raise CatalogueMoved(f"Imot rental split {url}: {len(codes)} vs {mismatch.total}, "
                             f"missing {len(missing)} visible IDs")
    print(f"Imot recovered {url}: {len(codes)} IDs by area", file=sys.stderr)
    return batches


def read_district(load, url, refresh=None):
    # Buffer one district so a moving result set can be retried without
    # leaking the first attempt into the city inventory or page counts.
    try:
        return list(district_pages(load, url))
    except CatalogueMoved as error:
        print(f"Imot retrying changed district {url}: {error}", file=sys.stderr)
    fresh = refresh or load
    try:
        return list(district_pages(fresh, url))
    except RentalCountMismatch as error:
        return recover_rental(fresh, url, error)


def collect(districts, load, observed, sale, refresh=None, *, oblast=False, refresh_index=None):
    base = OBLAST if oblast else SALE if sale else RENT
    seen, signatures, positions = {}, {}, {}
    total_raw = 0
    counts = []
    districts = districts.copy()
    pending = list(districts)
    completed = 0
    for position, slug in enumerate(pending):
        expected = districts[slug]
        local = set()
        try:
            url = base + '/' + slug
            reader = refresh if not sale and refresh and position >= len(districts) else load
            batches = read_district(reader, url, refresh)
            # A resumed district may contain intact pages with stale totals.
            # Refresh before merging so a retry cannot double-count listings.
            if refresh:
                codes = {item["code"] for batch in batches for item in batch}
                if abs(len(codes) - expected) > max(4, expected // 25):
                    if refresh_index:
                        updated = refresh_index()
                        if updated.keys() != districts.keys():
                            raise ValueError("Imot district list changed")
                        districts[slug] = expected = updated[slug]
                    batches = read_district(refresh, url)
        except recovery.Recoverable as error:
            # Give a moving rental district time to settle while scanning its
            # neighbors. Revisit up to three districts, each at most once.
            if not sale and not isinstance(error, CatalogueMoved):
                raise
            if position >= len(districts) or len(pending) >= len(districts) + 3:
                raise
            print(f"Imot deferring {slug}: {error}", file=sys.stderr)
            pending.append(slug)
            continue
        for items in batches:
            page = len(counts)
            counts.append(0)
            for item in items:
                total_raw += 1
                row = adapt(item, observed, sale, oblast=oblast)
                key = row['offer_id']
                local.add(key)
                if key in seen:
                    if seen[key] != row:
                        raise ValueError(f"conflicting Imot ID {key}")
                    continue
                seen[key], signatures[key], positions[key] = row, item['signature'], page
        # The footer counts lag the individual district pages.
        if abs(len(local) - expected) > max(4, expected // 25):
            raise ValueError(f"Imot district coverage {slug}: {len(local)} vs {expected}")
        if sale:
            completed += 1
            recovery.progress("districts", completed, len(districts))
        print(f"Imot {slug}: {len(local)} IDs ({len(seen)} total)", file=sys.stderr)
    if not seen or abs(len(seen) - sum(districts.values())) > max(1, sum(districts.values()) // 50):
        raise ValueError("incomplete Imot city inventory")

    # Use the oldest stable portal serial, independent of promoted order.
    kept, fingerprints = [], {}
    for key in sorted(seen):
        row = seen[key]
        if oblast and row['property_type'] not in REGIONAL_TYPES:
            continue
        terms = (row['neighborhood'].casefold(), row['property_type'], row['area_sqm'],
                 row['price_eur'], row['vat'], row['floor'], signatures[key])
        # A newly recovered ground/basement value must not qualify a pair
        # of otherwise similar commercial listings for automatic grouping.
        eligible = row['floor'] is not None and (row['floor'] > 0 or not commercial_identity(row['url']))
        if signatures[key] and row['price_eur'] and row['area_sqm'] and eligible:
            if terms in fingerprints:
                seen[fingerprints[terms]].setdefault('reposts', []).append(row['url'])
                print(f"Imot duplicate {key} kept {fingerprints[terms]}", file=sys.stderr)
                continue
            fingerprints[terms] = key
        counts[positions[key]] += 1
        kept.append(row)
    kept.sort(key=lambda r: positions[r['offer_id']])
    print(f"Imot cards={total_raw} ids={len(seen)} kept={len(kept)}", file=sys.stderr)
    return [dict(version="imot_oblast_sale-v1" if oblast else "imot_sale-v1" if sale else "imot-v1", search=base, pages=counts,
                 last_page=len(counts), total=len(kept), observed_at=observed), *kept]


def live(fetch, sale, cache=None, *, oblast=False):
    base = OBLAST if oblast else SALE if sale else RENT
    districts = index(fetch(base), base)
    now = datetime.now(timezone.utc)
    observed = now.isoformat()
    if cache:
        cache.mkdir(mode=0o700, parents=True, exist_ok=True)
        name = "sale" if sale else "rent"
        observed = recovery.start(cache, name)

    def load(url, fresh=False):
        if not cache:
            return page_data(fetch(url), url)
        path = cache / url.split('/obiavi/')[1].replace('/', '_')
        return recovery.checkpoint(path, observed, lambda: page_data(fetch(url), url), fresh)

    result = collect(districts, load, observed, sale, refresh=lambda url: load(url, fresh=True), oblast=oblast,
                     refresh_index=lambda: index(fetch(base), base))
    if cache:
        (cache / (name + ".start")).unlink()
    return result


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--live", action="store_true", required=True)
    parser.add_argument("--sale", action="store_true")
    args = parser.parse_args()
    cache = os.getenv('IMOT_CHECKPOINT_DIR')
    with httpx.Client(headers={"User-Agent": common.AGENT, "Accept-Language": "bg"},
                      timeout=30, trust_env=False) as client:
        def run(directory):
            reader = common.Reader(client, root=ROOT, encoding='cp1251', sales=args.sale)
            return live(reader.fetch, args.sale, directory or (Path(cache) if cache else None))

        try:
            common.emit(recovery.collect(run, "imot_sale") if args.sale else run(None))
        except (ValueError, KeyError, TypeError, IndexError, AttributeError, ArithmeticError, httpx.HTTPError) as exc:
            code = failure_code(exc)
            print("Imot collection rejected", code.name, file=sys.stderr)
            raise SystemExit(int(code)) from None
