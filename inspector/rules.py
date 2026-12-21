"""Candidate generation. Only derived numeric facts and rule names go to OpenCode."""
import hashlib
import json
import math
from collections import defaultdict
from statistics import median


def category(o):
    kind = o.get('property_type')
    return {'Магазин': 'Shop', 'Офис': 'Office', 'Offices': 'Office'}.get(kind, kind)


def area(o):
    if not o.get('area_max_sqm') and (o.get('area_sqm') or 0) > 0:
        return o['area_sqm']


def rent(o):
    if not o.get('price_from') and not o.get('price_usd') and (o.get('price_eur') or 0) > 0:
        return o['price_eur']


def finding(kind, facts, *offers):
    fields = 'source offer_id neighborhood property_type area_sqm price_eur floor lat lng vat price_from area_max_sqm'.split()
    rows = [{k: o.get(k) for k in fields} for o in offers]
    evidence = dict(rule=kind, **facts)
    # Ordinary movement of the reference sample should not reset a human decision.
    identity = evidence if kind != 'Rent outlier' else {'rule': kind, 'high': facts['times_district_median_per_sqm'] > 1}
    key = hashlib.sha256(json.dumps([1, rows, identity], sort_keys=True).encode()).hexdigest()
    for row, offer in zip(rows, offers):
        row['url'] = offer.get('url')
    return key, json.dumps(rows), json.dumps(evidence)


def inspect(offers, archive=()):
    groups, exact, units, nearby = (defaultdict(list) for _ in range(4))
    active = sorted((o for o in offers if not o.get('missing_count')
                     and o.get('lifecycle', 'active') == 'active'),
                    key=lambda o: (o['source'], str(o['offer_id'])))
    for o in active:
        a, p, kind = area(o), rent(o), category(o)
        district = (o.get('neighborhood') or '').strip().casefold()
        floor = o.get('floor')
        if any(o.get(k) is not None and o[k] <= 0 for k in ('price_eur', 'area_sqm')):
            yield finding('Invalid terms', {'nonpositive_value': True}, o)
        history = o.get('history') or []
        if p and a and len(history) > 1:
            prev = history[1]
            if (rent(prev) and area(prev) == a and not prev.get('baseline')
                    and o.get('vat') == prev.get('vat')):
                ratio = p / rent(prev)
                if ratio >= 2 or ratio <= .5:
                    yield finding('Rent change', {'change_percent': round(100*(ratio-1), 1)}, o)
        if not kind:
            continue
        if a and p and district:
            groups[kind, district, o.get('vat')].append(o)
            if floor is not None:
                exact[kind, district, o.get('vat'), a, p, floor].append(o)
        r = o.get('resolution') or {}
        if r.get('status') == 'unit_confirmed' and r.get('unit_id'):
            units[r.get('version'), r.get('building_id'), r['unit_id']].append(o)
        if a and o.get('lat') is not None and o.get('lng') is not None:
            nearby[kind].append(o)

    for group in groups.values():
        if len(group) < 10:
            continue
        typical = median(rent(o) / area(o) for o in group)
        for o in group:
            ratio = rent(o) / area(o) / typical
            if ratio < .3 or ratio > 3:
                yield finding('Rent outlier', {'times_district_median_per_sqm': round(ratio, 3),
                                               'sample_size': len(group)}, o)

    for old in archive:
        if old.get('lifecycle') != 'withdrawn' or not area(old) or not rent(old):
            continue
        district = (old.get('neighborhood') or '').strip().casefold()
        key = (category(old), district, old.get('vat'), area(old), rent(old), old.get('floor'))
        matches = exact.get(key, [])
        if len(matches) == 1 and old['source'] == matches[0]['source'] and str(old['offer_id']) != str(matches[0]['offer_id']):
            yield finding('Possible relisting', {'same_terms_new_id': True}, old, matches[0])

    seen = set()

    def pair(x, y, **facts):
        key = tuple(sorted((x['source'], str(x['offer_id'])) for x in (x, y)))
        if key in seen or key[0] == key[1]:
            return
        seen.add(key)
        facts['same_portal'] = x['source'] == y['source']
        yield finding('Possible duplicate', facts, x, y)

    for group in units.values():
        for o in group[1:]:
            yield from pair(group[0], o, confirmed_same_unit=True)
    for group in nearby.values():
        cells = defaultdict(list)
        for o in group:
            x, y = o['lat']*111000, o['lng']*81900
            i, j = int(x//100), int(y//100)
            for u in range(i-1, i+2):
                for v in range(j-1, j+2):
                    for other in cells.get((u, v), ()):
                        if o['source'] == other['source']:
                            continue
                        floors = {o.get('floor'), other.get('floor')} - {None}
                        delta = abs(area(o)-area(other)) / min(area(o), area(other))
                        distance = math.hypot(x-other['lat']*111000, y-other['lng']*81900)
                        if len(floors) <= 1 and delta <= .03 and distance <= 100:
                            yield from pair(other, o, approximate_distance_m=round(distance),
                                            area_difference_percent=round(100*delta, 2))
            cells[i, j].append(o)
    # Large identical clusters often represent standardised units in one development.
    for group in exact.values():
        if len(group) == 2:
            yield from pair(*group, same_district_type_floor_area_rent=True)
