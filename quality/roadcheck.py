"""Street-type tests on masked district/name groups, never on a map point.

Read-only reference sources, plus temporary tables in the snapshot replay.
Use only named street features and their labelled alternatives from the pinned
© OpenStreetMap contributors extract (ODbL). No names or coordinates in results.
"""
import argparse
from collections import Counter, defaultdict
import csv
from hashlib import sha256
import json
from pathlib import Path
import sys

from address import street
from cohorts import read, shop
from geography import district_key, label_parts
from links import district
from metrics import render, score
from osm import DIGEST
from streets import AREAS, simplify

ALTERNATIVES = {"official_name:bg": "official", "name:bg": "local", "alt_name:bg": "alternate",
                "short_name:bg": "short", "old_name:bg": "old"}
TYPES = frozenset(("ul", "pl", "bul"))


def sql(path, places):
    import osmium
    if sha256(path.read_bytes()).hexdigest() != DIGEST:
        raise ValueError("use the pinned OSM reference")
    print("""
BEGIN;
SET LOCAL jit=off;
CREATE TEMP TABLE alts (family text, primary_name text, spelling text, shape text) ON COMMIT DROP;
COPY alts FROM STDIN WITH (FORMAT CSV);""")
    writer = csv.writer(sys.stdout, lineterminator="\n")
    factory = osmium.geom.WKTFactory()
    items = (osmium.FileProcessor(str(path)).with_locations()
             .with_filter(osmium.filter.KeyFilter(*ALTERNATIVES)))
    for way in items:
        if not way.is_way() or not way.tags.get("highway") or not (name := way.tags.get("name")):
            continue
        if not all(n.location.valid() for n in way.nodes) or len(way.nodes) < 2:
            continue
        for key, family in ALTERNATIVES.items():
            label = way.tags.get(key)
            if label and label != name and ";" not in label:
                writer.writerow((family, name, label, factory.create_linestring(way)))
    print(r"\.")
    print("""
CREATE TEMP TABLE other (id bigint, road text, geom geometry) ON COMMIT DROP;
COPY other FROM STDIN WITH (FORMAT CSV);""")
    if places:
        from overture import validated
        _, records = validated(places)
        writer.writerows((i, road, f"SRID=4326;POINT({x} {y})")
                         for i, (road, _, x, y) in enumerate(records))
    print(r"\.")
    print(r"""
SELECT json_build_array('variant',family,primary_name,spelling,area)
FROM (
 SELECT DISTINCT a.family,a.primary_name,a.spelling,location_district(n.properties->>'kvname') AS area
 FROM alts a JOIN sofiaplan_neighborhoods n ON ST_Intersects(n.geom,ST_GeomFromText(a.shape,4326))
) q ORDER BY family,primary_name COLLATE "C",spelling COLLATE "C",area COLLATE "C";
-- A point may identify its own reference district only. Never transfer
-- it to a commercial offer. Exclude ambiguous boundaries and multi-points.
WITH items AS (
 SELECT 'census' AS origin,id,properties->>'nstreetnam' AS road,geom
 FROM sofiaplan_census_addresses WHERE properties->>'ecode_settlem'='68134'
    AND properties->>'nstreetnam' ~ '^(УЛ|БУЛ|ПЛ)[.]' AND ST_NPoints(geom)=1
 UNION ALL SELECT 'places',id,road,geom FROM other
), residents AS (
 SELECT i.origin,i.id,i.road,min(location_district(n.properties->>'kvname')) AS area
 FROM items i JOIN sofiaplan_neighborhoods n ON ST_Covers(n.geom,i.geom)
 GROUP BY i.origin,i.id,i.road HAVING count(*)=1
)
SELECT json_build_array('masked',origin,road,area,count(*)) FROM residents
 GROUP BY origin,road,area ORDER BY origin,road COLLATE "C",area COLLATE "C";
ROLLBACK;""")


def one(options):
    return next(iter(options)) if len(options) == 1 else None


class Evidence:
    """A local hint can challenge a type, never emit a name or coordinate."""
    def __init__(self):
        self.map = defaultdict(set)
        self.numbers = defaultdict(lambda: defaultdict(set))
        self.spellings = defaultdict(set)
        self.aliases = defaultdict(lambda: defaultdict(set))
        self.areas = {}
        self.samples = defaultdict(lambda: defaultdict(set))
        self.raw = Counter()
        self.kept = Counter()

    def ingest(self, row):
        tag, *items = row
        if tag == 'osm_boundary':
            self.areas[items[0]] = items[1]
        elif tag in ('osm_road', 'osm_square'):
            road, districts = items
            if tag == 'osm_square':
                parsed = street(road) or street("пл. " + road)
                if not parsed or parsed[0] != "пл":
                    return
                token, original = simplify(parsed), parsed[1]
            else:
                token, original = label_parts(road)
            if token:
                for area in filter(None, districts):
                    self.map[area, token[1]].add(token[0])
                    self.spellings[area, token[1]].add(original)
        elif tag == 'cad_road':
            road, house, area = items
            parsed = street(road)
            if parsed and area:
                kind, name = simplify(parsed)
                self.numbers[area, name][kind].add(house)
                self.spellings[area, name].add(parsed[1])
        elif tag == 'variant':
            family, first, alt, area = items
            direct, _ = label_parts(first)
            other, _ = label_parts(alt)
            if direct and other and direct[1] != other[1]:
                if other[0] and direct[0] and direct[0] != other[0]:
                    return
                self.aliases[area, other[1]][family].add(direct[1])
        elif tag == 'masked':
            source, road, area, n = items
            self.raw[source] += n
            parsed = street(road)
            if parsed and self.areas.get(area) == 1:
                kind, name = simplify(parsed)
                self.samples[source][area, name].add(kind)
                self.kept[source] += n

    @classmethod
    def load(cls, reference, extra):
        index = cls()
        for path in (reference, extra):
            with path.open() as file:
                for line in file:
                    index.ingest(json.loads(line))
        if not index.map or not index.numbers or not index.samples['census']:
            raise ValueError("missing road or masked reference")
        return index

    def sources(self, ident):
        network = self.map.get(ident, set())
        explicit = network & TYPES
        numbers = self.numbers.get(ident, {})
        registry = {k for k, houses in numbers.items() if len(houses) >= 2}
        return network, explicit, registry

    def predictions(self, ident, *, independent_of=None):
        network, explicit, supported = self.sources(ident)
        numbers = self.numbers.get(ident, {})
        mapped, registered = one(explicit), one(supported)
        # One house with a contrary type counts as a veto, never a vote.
        unique = len(self.spellings.get(ident, ())) == 1
        strict = registered if len(numbers) == 1 and unique else None
        mixed = one(supported | explicit) if registered and network and unique else None
        checked = mixed if strict else None
        # The alternate spelling must belong to just one segment name in
        # this area. It cannot change the road type or cure a contradiction.
        variants = self.aliases.get(ident, {})
        official = one(variants.get("official", ()))
        other = self.map.get((ident[0], official), set()) if official else set()
        extended = checked
        if not network and strict and other and (other & TYPES) <= {strict}:
            extended = strict
        # The independent test source must never vote for itself.
        readings = [source.get(ident, set()) for tag, source in self.samples.items() if tag != independent_of]
        votes = set().union(*readings)
        return {
            "typed_map": mapped,
            "guess_untyped_street": "ul" if network == {None} else mapped,
            "two_house_numbers": registered,
            "explicit_both": mapped if mapped == registered and mapped else None,
            "include_untyped": mixed,
            "veto_single_opposition": checked,
            "also_official_spelling": extended,
            "other_source_veto": checked if not votes or votes == {checked} else None,
            "require_other_source": checked if checked and votes == {checked} else None,
            "require_all_sources": checked if checked and readings and all(x == {checked} for x in readings) else None,
        }

    def references(self):
        results = {}
        for source, labels in self.samples.items():
            tests = []
            for ident, expected in sorted(labels.items()):
                # Partition whole transliterations together, independent of
                # district, reference type and prevalence. Do not tune on it.
                split = sha256(ident[1].encode()).digest()[0] < 64
                tests.append((split, self.predictions(ident, independent_of=source), one(expected)))
            def measure(part):
                return {k: score((result[k], actual) for holdout, result, actual in tests if not part or holdout)
                        for k in tests[0][1]}
            results[source] = dict(points=self.raw[source], parsed=self.kept[source], groups=len(tests),
                                   ambiguous=sum(t is None for _, _, t in tests),
                                   all=measure(False), held_out_names=measure(True))
        return results

    def review(self, row):
        clue = row.get("clue")
        if not clue:
            return None
        area = district_key(district(row))
        area = AREAS.get(area, area)
        if self.areas.get(area) != 1:
            return None
        ident = (area, clue["name"])
        kind = clue["kind"]
        network, explicit, registered = self.sources(ident)
        evidence = self.predictions(ident)
        state = "unresolved"
        if len(explicit) > 1 or len(registered) > 1:
            state = "several_types"
        elif explicit and registered and explicit != registered:
            state = "map_registry_disagree"
        elif evidence["veto_single_opposition"]:
            state = ("consistent" if kind in registered else "check_type")
        elif one(registered) and kind not in registered:
            state = "different_registry_type"
        elif one(explicit) and kind not in explicit:
            state = "different_map_type"
        aliases = self.aliases.get(ident, {})
        return (state, network == {None}, evidence, sorted(aliases) if not network else [], ident)

    def flag(self, row):
        test = self.review(row)
        if not test:
            return None
        state, _, marks, _, _ = test
        if state == "check_type":
            return ("street_type_recheck" if marks["require_other_source"] else "street_type_sources_split")
        if state in ("map_registry_disagree", "different_registry_type", "different_map_type"):
            return "street_type_" + state
        return None

    def listings(self, rows):
        groups = [row for row in rows if row.get('clue')]
        events, aliases, untyped = Counter(), Counter(), Counter()
        emitted, agree = Counter(), Counter()
        compared_names = defaultdict(set)
        checks = defaultdict(Counter)
        mismatch_names = set()
        for row in groups:
            result = self.review(row)
            if result is None:
                events["no_unique_district"] += 1
                continue
            state, plain, decisions, alternatives, ident = result
            if state == "check_type":
                mismatch_names.add(ident)
            if state in ("check_type", "map_registry_disagree", "different_registry_type", "different_map_type"):
                readings = []
                for source in ("census", "places"):
                    opinions = self.samples.get(source, {}).get(ident)
                    if not opinions:
                        readings.append("unknown")
                    elif len(opinions) > 1:
                        readings.append("mixed")
                    else:
                        readings.append("agree" if row["clue"]["kind"] in opinions else "differ")
                checks[state]["census_" + readings[0] + "_places_" + readings[1]] += 1
            events[state] += 1
            if plain:
                untyped[state] += 1
            aliases.update(alternatives)
            for tag, kind in decisions.items():
                emitted[tag] += kind is not None
                agree[tag] += kind == row['clue']['kind']
                if kind:
                    compared_names[tag].add(ident)
        return dict(clues=len(groups), evidence=events, untyped=untyped, other_names=aliases,
                    type_check_groups=len(mismatch_names), external_vs_ad=checks,
                    markers={k: dict(compared=n, groups=len(compared_names[k]), agree=agree[k], differ=n-agree[k])
                             for k, n in emitted.items()})


def benchmark(folder):
    index = Evidence.load(folder / "geo-osm.jsonl", folder / "road-types.jsonl")
    results = {"reference": index.references(), "snapshots": {}}
    for db in ("quality", "early", "prior"):
        path = folder / (db + ".v2.jsonl")
        if path.exists():
            rows = read(path)
            results["snapshots"][db] = {"all": index.listings(rows),
                                        "pilot": index.listings([r for r in rows if shop(r)])}
    return results


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    group = cli.add_mutually_exclusive_group(required=True)
    group.add_argument("--sql", type=Path)
    group.add_argument("--report", type=Path)
    cli.add_argument("--places", type=Path)
    args = cli.parse_args()
    if args.sql:
        sql(args.sql, args.places)
    else:
        print(render(benchmark(args.report)), end="")
