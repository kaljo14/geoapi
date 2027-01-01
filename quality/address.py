"""Offline, candidate-only Sofia address index and spatial cross-check.

The index never receives the probe geometry or its containing building. No
point, apartment or entrance is returned. Multiple structures block a match.
"""
from collections import Counter, defaultdict
from dataclasses import dataclass
from functools import lru_cache
import hashlib
import json
from pathlib import Path
import re
import sys
import unicodedata

PREFIX = {"ул": "ул", "улица": "ул", "бул": "бул", "булевард": "бул",
          "пл": "пл", "площад": "пл"}
TITLES = {"д р": "доктор", "ген": "генерал", "проф": "професор", "акад": "академик",
          "арх": "архитект", "инж": "инженер", "полк": "полковник",
          "подполк": "подполковник", "пор": "поручик", "подпор": "подпоручик"}
ROMAN = str.maketrans(dict(zip("абвгдежзийклмнопрстуфхцчшщъьюя",
                               "a b v g d e zh z i y k l m n o p r s t u f h ts ch sh sht a y yu ya".split())))
HOUSE = re.compile(r"([1-9][0-9]{0,3})\s*([а-яa-z]?)")
ROAD = re.compile(r"(улица|ул|булевард|бул|площад|пл)(?:\.\s*|\s+)(.+)")
EARLIER_ROAD = re.compile(r"(?:^|,\s*)(?:ул|улица|бул|булевард|пл|площад)(?:[.]|\s)[^№]*,")
OLD = re.compile(r"(ул|бул|пл) .+ [0-9]+[а-яa-z]?")
SECTORS = ("retail", "office", "food", "storage", "health_social", "personal_services", "sport_leisure",
           "administrative", "childcare")
CANONICAL = re.compile(r'(?:гр\.\s*софия,\s*(?:(?:район|р-н) [^,№]+,\s*)?)?'
                       r'(?P<road>[^,№]+?)\s*№\s*(?P<house>[^,№]+)'
                       r'(?P<extra>,\s*(?:бл|вх|блок|вход)\.?\s+.{1,60})?')


def norm(label):
    return " ".join(unicodedata.normalize("NFC", label).casefold().split())


@lru_cache(maxsize=30000)
def street(label, titles=False):
    """Keep the street type. No initials, aliases of people or fuzzy edits."""
    match = ROAD.fullmatch(norm(label))
    if not match:
        return None
    raw = match[2].strip(' "„“”«»')
    if not re.fullmatch(r"[а-яa-z0-9. \-–]{1,85}", raw):
        return None
    name = " ".join(re.findall(r"[а-яa-z0-9]+", raw))
    if not name or not re.search("[а-яa-z]", name) or re.search(r"\b(?:вх|ап|бл|блок|офис|етаж|до)\b", name):
        return None
    if titles:
        for word, expanded in TITLES.items():
            if name.startswith(word + " "):
                name = expanded + name[len(word):]
                break
    return PREFIX[match[1]], name


def from_fields(road, number, suffix=None, *, titles=False):
    if not road or not number:
        return None
    house = HOUSE.fullmatch(norm(number))
    name = street(road, titles)
    if not name or not house or (suffix and house[2] != norm(suffix)):
        return None
    return (*name, house[1] + house[2])


def parse(raw, *, titles=False):
    """Return (key, qualified). A block/entrance is never discarded for uniqueness."""
    if raw and (m := CANONICAL.fullmatch(norm(raw))):
        return from_fields(m["road"], _letter(m["house"]), titles=titles), bool(m["extra"])
    return None, False


@dataclass(frozen=True)
class Result:
    status: str
    building: str | None = None


class Index:
    def __init__(self):
        self.by_key = defaultdict(set)
        self.qualified = set()

    def add(self, key, building, qualified=False):
        if key:
            self.by_key[key].add(building)
            if qualified:
                self.qualified.add(key)

    def lookup(self, key):
        ids = self.by_key.get(key, ())
        if not ids:
            return Result("none")
        if len(ids) != 1 or key in self.qualified:
            return Result("ambiguous")
        return Result("review", next(iter(ids)))


def road_slug(road):
    return (" ".join(re.findall("[a-z0-9]+", norm(road).translate(ROMAN)))).strip()


def _registry(raw):
    # Only for a trusted, structured Sofia registry address. Blocks and
    # entrances contribute to ambiguity but cannot support a unique hit.
    if not raw or not raw.startswith("гр. София,") or raw.count("№") != 1:
        return None, False
    before, after = raw.split("№")
    road = before.rsplit(",", 1)[-1]
    number, sep, _ = after.partition(",")
    return from_fields(road, _letter(number), titles=True), bool(sep)


def _votes(candidate, competitors, auxiliary, *, filter_use=False):
    if not candidate.building:
        return candidate
    if any(v.status == "ambiguous" or (v.building and v.building != candidate.building) for v in competitors):
        return Result("ambiguous")
    if filter_use and candidate.building in auxiliary:
        return Result("use_check")
    return candidate


def _letter(number):
    # A hyphen followed by exactly one Cyrillic letter is a suffix.
    # "12-14", "12/14" and letters following numeric ranges never collapse.
    return re.sub(r"^([1-9][0-9]{0,3}) *- *([а-яА-Я])$", r"\1\2", (number or "").strip())


def fold(road):
    """Split by canonical road without consulting a house number or outcome."""
    parsed = street(road, titles=True) if road else None
    name = " ".join(parsed) if parsed else norm(road or "")
    return "holdout" if hashlib.sha256(name.encode()).digest()[0] < 64 else "development"


class Registry:
    """Candidate-only index. Probe labels and target geometry are not stored."""

    def __init__(self):
        self.raw, self.exact, self.expanded = Index(), Index(), Index()
        self.apartments = Index()
        self.studios, self.garages = Index(), Index()
        self.outlines = Index()
        self.typed_outlines = Index()
        self.local_roads = Index()
        self.map_loaded = False
        self.roads = defaultdict(set)
        self.types = defaultdict(set)
        self.seen, self.auxiliary = set(), set()
        self.multiple_roads = set()
        self.dataset = None

    def add_building(self, building, address, old, is_auxiliary):
        if building in self.seen or not re.fullmatch(r"68134(?:\.[0-9]+){3}", building):
            raise ValueError("wrong or duplicated building identity")
        self.seen.add(building)
        if is_auxiliary:
            self.auxiliary.add(building)
        if old and OLD.fullmatch(old):
            self.raw.add(old, building)
        key, qualified = parse(address)
        self.exact.add(key, building, qualified)
        broad, extra = _registry(address)
        self.expanded.add(broad, building, extra)
        if broad:
            # Keep competing records in every index. Dropping an
            # intersection outright could make another building unique.
            if EARLIER_ROAD.search(norm(address)):
                self.multiple_roads.add(building)
            for k in (key, broad):
                if k:
                    self.roads[road_slug(" ".join(k[:2]))].add(broad[:2])
            self.types[broad[1]].add(broad[0])

    def add_support(self, building, road, number, *, role="apartment"):
        if building not in self.seen:
            raise ValueError("unrecognised supporting parent")
        store = {"apartment": self.apartments, "garage": self.garages, "studio": self.studios}.get(role)
        if store is None:
            raise ValueError("target use cannot supply corroboration")
        store.add(from_fields(road, _letter(number), titles=True), building)

    @classmethod
    def load(cls, path, probes=None, osm=None):
        instance = cls()
        with Path(path).open(encoding="utf-8") as file:
            for line in file:
                item, *data = json.loads(line)
                if item == "dataset":
                    if instance.dataset is not None:
                        raise ValueError("ambiguous dataset")
                    instance.dataset, = data
                elif item == "building":
                    instance.add_building(*data)
                elif item == "support":
                    instance.add_support(*data)
                elif item == "additional":
                    role, *support = data
                    instance.add_support(*support, role=role)
                elif item == "probe":
                    if probes is not None:
                        probes.append(("census", *data))
                elif item == "unit":
                    if probes is not None:
                        kind, road, number, old, parent = data
                        # The earlier reference format used the raw unit
                        # kind 'other' solely for the office probes.
                        probes.append(("office" if kind == "other" else kind, road, number, None, old, [parent]))
                else:
                    raise ValueError("unexpected reference row")
        if not instance.dataset or not instance.seen:
            raise ValueError("incomplete reference set")
        if osm:
            instance.add_osm(osm, probes)
        return instance

    def add_osm(self, path, probes):
        self.map_loaded = True
        with Path(path).open(encoding="utf-8") as file:
            for line in file:
                item, *data = json.loads(line)
                if item != "osm_probe":
                    continue
                kind, road, number, old, fallback, contained, *nearby = data
                if any(b not in self.seen for b in contained):
                    raise ValueError("outline reference from a different dataset")
                typed = bool(ROAD.fullmatch(norm(road)))
                corrected, alternate = self.osm_keys(road, number, fallback)
                if kind == "building":
                    k = from_fields(corrected, _letter(number), titles=True)
                    typed_nearby = {x for name in (nearby[0] if nearby else ()) if
                                    (x := street(name, titles=True)) and k and x[1] == k[1]}
                    for anchor in contained:
                        self.outlines.add(k, anchor)
                        if typed:
                            self.typed_outlines.add(k, anchor)
                        if typed or (k and typed_nearby == {k[:2]}):
                            self.local_roads.add(k, anchor)
                if probes is not None:
                    group = "osm_" + kind + ("_typed" if typed else "_missing_type")
                    probes.append((group, corrected, number, None, alternate or old, contained))

    def candidates(self, key, broad, old, *, use_osm=False):
        original = self.raw.lookup(old)
        strict = self.exact.lookup(key)
        titles = self.expanded.lookup(broad)
        guarded = _votes(titles, [original, strict], self.auxiliary)
        checked = _votes(guarded, [], self.auxiliary, filter_use=True)
        evidence = self.apartments.lookup(broad)
        veto = _votes(checked, [evidence], self.auxiliary)
        corroborated = veto
        if veto.building and evidence.building != veto.building:
            corroborated = Result("uncorroborated")
        # A deliberately separate experiment. An apartment parent alone
        # can point at an adjacent structure and is never offered by review().
        fallback = veto
        if veto.status == "none":
            fallback = _votes(evidence, [original, strict], self.auxiliary, filter_use=True)
        results = {"legacy": original, "strict": strict, "expanded": titles,
                   "guarded": guarded, "use_check": checked, "apartment_veto": veto,
                   "corroborated": corroborated, "apartment_fallback": fallback}
        studio, garage = self.studios.lookup(broad), self.garages.lookup(broad)
        results["studio_veto"] = _votes(corroborated, [studio], self.auxiliary)
        results["additional_veto"] = _votes(results["studio_veto"], [garage], self.auxiliary)
        # Compare other independently coded uses separately. Never let a
        # garage supply a candidate building or resolve a multi-match.
        joint = _votes(veto, [studio, garage], self.auxiliary)
        if joint.building and joint.building not in (evidence.building, studio.building):
            joint = Result("uncorroborated")
        results["apartment_or_studio"] = joint
        if use_osm:
            outline = self.outlines.lookup(broad)
            results["outline_veto"] = _votes(veto, [outline], self.auxiliary)
            results["outline_required"] = self.require_outline(veto, outline)
            results["both_required"] = self.require_outline(corroborated, outline)
            # Do not let a guessed street type provide positive evidence.
            # Conflicting inferred support still vetoes a typed match.
            results["typed_required"] = self.require_outline(
                results["both_required"], self.typed_outlines.lookup(broad))
            results["typed_veto"] = _votes(results["typed_required"], [studio, garage], self.auxiliary)
            for name, result in (("typed_or_local", corroborated), ("local_veto", results["additional_veto"]),
                                 ("local_joint", joint)):
                results[name] = self.require_outline(self.require_outline(result, outline), self.local_roads.lookup(broad))
        return results

    @staticmethod
    def require_outline(candidate, outline):
        if not candidate.building or candidate.building == outline.building:
            return candidate
        return Result("uncorroborated" if outline.status == "none" else "conflict")

    def review(self, address, *, building_id=None):
        """Use only on an explicit property address from the Sofia market."""
        key, extra = parse(address)
        if extra or key is None:
            return Result("qualified" if extra else "invalid")
        broad, _ = parse(address, titles=True)
        supported = self.map_loaded or bool(self.outlines.by_key)
        candidates = self.candidates(key, broad, " ".join(key), use_osm=supported)
        candidate = candidates["local_joint" if supported else "additional_veto"]
        if candidate.building in self.multiple_roads:
            return Result("ambiguous")
        if building_id and candidate.building != building_id:
            return Result("conflict")
        return candidate

    def osm_keys(self, road, number, fallback):
        # OSM commonly omits the type. This experiment permits a missing
        # type only when the entire known name has exactly one street type.
        # Compare it separately. It cannot provide positive support on its own.
        if ROAD.fullmatch(norm(road)):
            return road, None
        tentative = street("ул. " + road, titles=True)
        options = self.types.get(tentative[1], ()) if tentative else ()
        if len(options) == 1:
            prefix = next(iter(options))
            return prefix + ". " + road, prefix + fallback[2:] if fallback else None
        return road, None


class OtherUses:
    """Optional second check on an existing proposal, never a geocoder.

    Withhold the entire advertised sector when looking for additional
    commercial support. A conflict or missing evidence can only veto.
    """

    def __init__(self, probes):
        self.uses = defaultdict(Index)
        self.census = Index()
        for group, road, number, suffix, _, ids in probes:
            if group not in SECTORS and group != "census":
                continue
            k = from_fields(road, _letter(number), suffix, titles=True)
            for building in ids or []:
                store = self.census if group == "census" else self.uses[group]
                store.add(k, building)

    def screen(self, candidate, sector, address):
        if sector not in SECTORS:
            raise ValueError("specify one registered commercial use")
        if not candidate.building:
            return candidate
        k, extra = parse(address, titles=True)
        if not k or extra:
            return Result("invalid")
        return self.corroborate(candidate, k, excluded=sector)

    def corroborate(self, candidate, k, *, excluded=None):
        """Only for external checks, unless the entire target use is excluded."""
        votes = [store.lookup(k) for role, store in self.uses.items() if role != excluded]
        checked = _votes(candidate, votes, ())
        if checked.building and not any(v.building == checked.building for v in votes):
            return Result("uncorroborated")
        return checked


def add_places(probes, places):
    """Keep distinct points and literal spelling groups for diagnostic use.

    A spelling has a label only when all its distinct points fall inside
    the same single building. Canonical groups are checked separately.
    """
    grouped = defaultdict(list)
    with Path(places).open(encoding="utf-8") as file:
        for line in file:
            tag, road, house, old, contained = json.loads(line)
            if tag != "place" or not from_fields(road, house):
                raise ValueError("unexpected place comparison")
            grouped[road, house, old].append(contained)
            probes.append(("place", road, house, None, old, contained))
    for (road, house, old), anchors in grouped.items():
        unanimous = anchors[0] if all(a == anchors[0] and len(a) == 1 for a in anchors) else []
        probes.append(("place_unique", road, house, None, old, unanimous))


def consensus(values):
    """One vote per canonical address. An abstention blocks unanimity."""
    split, reference, first = values[0]
    if any(group != split for group, _, _ in values):
        raise ValueError("address spellings crossed the holdout split")
    anchor = reference if all(label == reference for _, label, _ in values) else None
    choices = {
        stage: item if all(result[stage] == item for _, _, result in values) else Result("variants")
        for stage, item in first.items()
    }
    return split, anchor, choices


def evaluate(path, osm=None, places=None):
    probes = []
    reg = Registry.load(path, probes, osm)
    if places:
        add_places(probes, places)
    if not probes:
        raise ValueError("missing benchmark probes")
    counts = defaultdict(lambda: defaultdict(lambda: defaultdict(Counter)))
    distinct = defaultdict(set)
    screens = OtherUses(probes)
    variants = defaultdict(list)

    def tally_results(group, split, anchor, results):
        original = results["legacy"]
        for stage, candidate in results.items():
            for partition in (split, "all"):
                tally = counts[group][partition][stage]
                tally["addresses"] += 1
                tally[candidate.status] += 1
                if anchor:
                    tally["anchors"] += 1
                    if candidate.building:
                        tally["agree" if candidate.building == anchor else "disagree"] += 1
                        distinct[group, partition, stage].add((candidate.building, anchor))
                        if not original.building:
                            tally["new_agree" if candidate.building == anchor else "new_disagree"] += 1
                    elif original.building:
                        tally["held_agree" if original.building == anchor else "held_disagree"] += 1
                elif candidate.building:
                    tally["unverified"] += 1

    for group, road, number, suffix, old, contained in probes:
        key = from_fields(road, _letter(number), suffix)
        broad = from_fields(road, _letter(number), suffix, titles=True)
        # Keep whole road names together including expanded title variants.
        split = fold(road)
        if contained and any(b not in reg.seen for b in contained):
            raise ValueError("spatial reference from a different dataset")
        anchor = contained[0] if contained and len(contained) == 1 else None
        # Never grade an OSM probe using any OSM-derived spatial anchor.
        results = reg.candidates(key, broad, old, use_osm=bool(osm) and not group.startswith("osm_"))
        if not group.startswith("osm_"):
            # Measure the exact, stricter public entry point as well as
            # component strategies on trusted separate street/number fields.
            address = f"{road} №{number}"
            candidate = reg.review(address) if broad else Result("invalid")
            results["cli"] = candidate
            if group in SECTORS:
                results["sector_screen"] = screens.screen(candidate, group, address)
                # Never evaluate a census probe against itself. This is
                # only a stress test of a proposed veto on commercial rows.
                results["census_veto"] = _votes(candidate, [screens.census.lookup(broad)], ())
        if group.endswith("_missing_type"):
            results["type_recovery"] = results["legacy"]
            results["legacy"] = Result("none")
        if group in ("place", "place_unique"):
            results["commercial_support"] = screens.corroborate(candidate, broad)
            if group == "place_unique":
                variants[broad].append((split, anchor, results))
        tally_results(group, split, anchor, results)
    for values in variants.values():
        tally_results("place_canonical", *consensus(values))
    # Retail, office and service units often share one building. Summing
    # per-sector distinct counts would exaggerate the evidence.
    for aggregate, members in (("commercial", SECTORS), ("retail_office", SECTORS[:2]),
                               ("additional_uses", SECTORS[2:])):
        for group in members:
            for partition, strategies in counts.get(group, {}).items():
                for stage, tally in strategies.items():
                    counts[aggregate][partition][stage].update(tally)
                    distinct[aggregate, partition, stage].update(distinct.get((group, partition, stage), ()))
    for (group, partition, stage), values in distinct.items():
        counts[group][partition][stage].update(
            distinct_agree=sum(left == right for left, right in values),
            distinct_disagree=sum(left != right for left, right in values))
    return ({"dataset": reg.dataset, "buildings": len(reg.seen),
             "multiple_registry_roads": len(reg.multiple_roads), "results": counts}, reg.roads)


if __name__ == "__main__":
    import argparse
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("references", type=Path)
    parser.add_argument("--osm", type=Path, help="result of the optional geometry benchmark")
    parser.add_argument("--review", help="private, complete Sofia address. Use - to read a line from stdin")
    parser.add_argument("--sector", choices=SECTORS, help="require support from a different registered use")
    parser.add_argument("--building-id", help="optional explicit identifier, used only to veto a conflicting result")
    args = parser.parse_args()
    if args.review:
        probes = [] if args.sector else None
        registry = Registry.load(args.references, probes, osm=args.osm)
        address = sys.stdin.readline().strip() if args.review == "-" else args.review
        result = registry.review(address, building_id=args.building_id)
        if args.sector:
            result = OtherUses(probes).screen(result, args.sector, address)
        print(json.dumps({"dataset": registry.dataset, "status": result.status,
                          "building": result.building, "review_only": True, "sector_excluded": args.sector,
                          "outline_check": bool(args.osm), "precision": "building" if result.building else None}))
    elif args.sector or args.building_id:
        parser.error("--sector and --building-id require --review")
    else:
        print(json.dumps(evaluate(args.references, args.osm)[0], indent=2, sort_keys=True))
