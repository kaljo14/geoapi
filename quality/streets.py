"""Offline evidence about entire streets. Never complete an ad's address.

District co-occurrence, spelling agreement and identity are different tests.
The dictionaries know no ad IDs, and this module emits aggregate counts only.
"""
import argparse
from collections import Counter, defaultdict
import json
from pathlib import Path

from address import _registry, fold, from_fields, road_slug, street
from cohorts import panels, read
from geography import Roads, district_key, label_parts
from links import district
from metrics import render, score


# Exact whole-area labels already used on the map. Do not select one
# subdivision of a multi-part area and do not collapse industrial zones.
AREAS = {
    "пзилиянци": "промишленазонаилиянци", "пзхладилника": "промишленазонахладилника",
    "жгрзоопарк": "жилищнагрупазоопарк", "разсадника": "разсадникаконьовица",
    "триъгълника": "триъгълниканадежда", "мтгърдоваглава": "мгърдоваглава",
}


def abbreviated(short, long):
    """Whole token prefixes, with equal arity, unchanged last name and type."""
    first, rest = short[1].split(), long[1].split()
    if (short[0] != long[0] or len(first) != len(rest) or len(rest) < 2 or short == long
            or first[-1] != rest[-1] or len(rest[-1]) < 4):
        return False
    return all(a == b or (2 <= len(a) <= 4 and len(b) >= len(a) + 2 and b.startswith(a))
               for a, b in zip(first[:-1], rest[:-1]))


def simplify(label):
    return tuple(map(road_slug, label[:2]))


class Directory:
    def __init__(self):
        self.map = defaultdict(set)
        self.regions = defaultdict(set)
        self.last = defaultdict(set)
        self.numbers = defaultdict(set)
        self.near = {}
        self.squares = set()

    def mapped(self, area, name, scopes):
        if area:
            parsed = street(name) or street("пл. " + name)
            if not parsed or parsed[0] != "пл":
                return
            token, original = simplify(parsed), parsed[1]
            self.squares.add(token)
        else:
            token, original = label_parts(name)
            if not token:
                return
        self.map[token].add(original)
        self.regions[token].update(r for r in scopes if r)
        if token[1]:
            self.last[token[0], token[1].split()[-1]].add(token)

    def registered(self, name, number, region):
        if parsed := street(name):
            token = simplify(parsed)
            self.numbers[token, None].add(number)
            if region:
                self.numbers[token, region].add(number)

    @classmethod
    def load(cls, path):
        instance = cls()
        with Path(path).open(encoding="utf-8") as file:
            for line in file:
                kind, *data = json.loads(line)
                if kind in ("osm_square", "osm_road"):
                    instance.mapped(kind == "osm_square", *data)
                elif kind == "cad_road":
                    instance.registered(*data)
                elif kind == "osm_separation":
                    name, region, band = data
                    token, _ = label_parts(name)
                    if token:
                        k = token, region
                        instance.near[k] = min(instance.near.get(k, 250), band)
        if not instance.map or not instance.numbers:
            raise ValueError("use the current street, square and registry reference")
        return instance

    def spelling(self, token, *, expand=False, require_registry=False, untyped=False):
        """Return a key for evaluation only. Never reverse-transliterate."""
        selected = token
        mapped = token
        if token not in self.map:
            if untyped and (None, token[1]) in self.map:
                mapped = None, token[1]
            elif not expand or (None, token[1]) in self.map:
                return None
            else:
                last = token[1].split()[-1]
                options = {(token[0], k[1]) for kind in (token[0], None)
                           for k in self.last.get((kind, last), ()) if abbreviated(token, (token[0], k[1]))}
                if len(options) != 1:
                    return None
                selected, = options
                mapped = selected if selected in self.map or not untyped else (None, selected[1])
        if len(self.map.get(mapped, ())) != 1:
            return None
        if selected != token and require_registry and len(self.numbers.get((selected, None), ())) < 2:
            return None
        return selected

    def evidence(self, row, roads):
        hint = row["clue"]
        token = hint["kind"], hint["name"]
        where = district_key(district(row))
        where = AREAS.get(where, where)
        baseline = roads.check(row)
        direct = token if token in self.map else (None, token[1])
        supported = self.spelling(token, expand=True, require_registry=True)
        if roads.boundaries.get(where) != 1:
            return baseline, "unresolved_area", None
        if direct in self.map:
            if len(self.map[direct]) > 1:
                return baseline, "collision", None
            if where in self.regions[direct]:
                state = "square" if direct in self.squares else "typed" if direct == token else "untyped"
                return baseline, state, None
            return baseline, "map_disagreement", self.near.get((direct, where))
        # Do not settle any disagreement by choosing a more convenient
        # district or by changing street type. Keep alternate sources apart.
        if len(self.numbers.get((token, where), ())) >= 2:
            return baseline, "registry_only", None
        if supported and supported != token and where in self.regions[supported]:
            return baseline, "abbreviation_review", None
        return baseline, "unresolved_name", None


def masks(index):
    """Shorten long non-final words in distinct known names, keeping the type."""
    for token, originals in index.map.items():
        if token[0] is None or len(originals) != 1:
            continue
        name, = originals
        *other, last = name.split()
        masked = " ".join([*(w[:2] if len(w) >= 5 else w for w in other), last])
        if masked != name:
            kind = {"ul": "ул", "bul": "бул", "pl": "пл"}[token[0]]
            yield (token[0], road_slug(masked)), token, fold(kind + ". " + name)


def aligned(path, registry):
    """Distinct address-name pairs on overlapping, same-number outlines.

    The registry name is the input. The outline name is the proxy label.
    No OSM building names supply the street-segment dictionary.
    """
    records, seen = {}, defaultdict(set)
    with Path(registry).open(encoding="utf-8") as file:
        for line in file:
            kind, *items = json.loads(line)
            if kind == "building":
                building, address, _, auxiliary = items
                label, extra = _registry(address)
                if label and not extra and not auxiliary:
                    road = address.split("№")[0].split(",")[-1]
                    records[building] = from_fields(road, label[2])
            elif kind == "probe" and items[4] and len(items[4]) == 1:
                # Spatially anchored SofiaPlan name -> cadastral building
                # name. The latter is also in the registry vote, so keep
                # this consistency check separate from outline evidence.
                origin = from_fields(*items[:3])
                target = records.get(items[4][0])
                if origin and target and origin[0] == target[0] and origin[2] == target[2]:
                    seen["census"].add((simplify(origin), simplify(target), fold(items[0])))
    with Path(path).open(encoding="utf-8") as file:
        for line in file:
            kind, *data = json.loads(line)
            if kind != "osm_probe" or data[0] != "building" or len(data[5]) != 1:
                continue
            origin = records.get(data[5][0])
            if not origin:
                continue
            target = from_fields(data[1], data[2])
            sample = "typed_outlines"
            if not target and not street(data[1]):
                # A name-only comparison cannot test the street type.
                target = from_fields(origin[0] + ". " + data[1], data[2])
                sample = "untyped_outlines"
            if not target or not origin or target[0] != origin[0] or target[2] != origin[2]:
                continue
            seen[sample].add((simplify(origin), simplify(target), fold(" ".join(origin[:2]))))
    return seen


def compare_cases(index, cases):
    results = {}
    for subset in ("all", "holdout"):
        sample = [(original, expected) for original, expected, split in cases if subset in ("all", split)]
        results[subset] = {stage: score((index.spelling(a, expand=expand, require_registry=guard, untyped=allow), b)
                                       for a, b in sample)
                           for stage, expand, guard, allow in (("typed", False, False, False),
                                                              ("expand", True, False, False),
                                                              ("registry", True, True, False),
                                                              ("untyped", False, False, True),
                                                              ("untyped_expand", True, False, True),
                                                              ("untyped_registry", True, True, True))}
    return results


def benchmark(path, registry, snapshots):
    roads = Roads(path)
    index = Directory.load(path)
    results = {"masked": compare_cases(index, list(masks(index))), "snapshots": {}}
    for kind, cases in aligned(path, registry).items():
        results[kind] = compare_cases(index, cases)
    for date, rows in snapshots.items():
        groups = {}
        for sample, items in (panels(rows) | {"all": rows}).items():
            tests = [index.evidence(row, roads) for row in items if row["clue"]]
            groups[sample] = {
                "clues": len(tests), "status": Counter(state for _, state, _ in tests),
                "changes": Counter(f"{before} -> {state}" for before, state, _ in tests),
                "nearby_disagreements_metres": Counter(str(band or "over_250_or_missing")
                                                      for _, state, band in tests if state == "map_disagreement")}
        results["snapshots"][date] = groups
    return results


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("osm", type=Path)
    cli.add_argument("references", type=Path)
    cli.add_argument("snapshot", type=Path)
    args = cli.parse_args()
    print(render(benchmark(args.osm, args.references, {"latest": read(args.snapshot)})), end="")
