"""Street-level consistency checks. No snapping, ranking or point returns."""
from collections import Counter, defaultdict
import json
from pathlib import Path
import re

from address import norm, road_slug, street
from cohorts import panels
from links import district


def district_key(label):
    return re.sub(r"[ .-]", "", re.sub(r"^(?:ж\.?к|кв)\.? +", "", norm(label)))


class Roads:
    def __init__(self, path):
        self.by_name = defaultdict(set)
        self.districts = defaultdict(set)
        self.boundaries = {}
        self.entrances = {}
        self.objects = {}
        with Path(path).open(encoding="utf-8") as file:
            for line in file:
                source, *data = json.loads(line)
                if source == "osm_road":
                    road, regions = data
                    named = street(road)
                    if named:
                        prefix = road_slug(named[0])
                    else:
                        named = street("ул. " + road)
                        prefix = None  # The map itself states no type.
                    if named:
                        token = prefix, road_slug(named[1])
                        self.by_name[token].add(named[1])
                        self.districts[token].update(r for r in regions if r)
                elif source == "osm_boundary":
                    self.boundaries[data[0]] = data[1]
                elif source == "osm_count":
                    self.objects[data[0]] = {"all": data[1], "valid": data[2]}
                elif source == "osm_entrance":
                    self.entrances[data[0]] = dict(zip(("pins", "zero", "one", "many"), data[1:]))
        if not self.by_name or not self.boundaries:
            raise ValueError("missing road or district reference")

    def check(self, row):
        hint = row["clue"]
        exact = hint["kind"], hint["name"]
        untyped = None, hint["name"]
        # Never change an explicit street type to make it match the reference.
        if self.by_name.get(exact):
            token = exact
        elif self.by_name.get(untyped):
            token = untyped
        else:
            return "not_attested"
        if len(self.by_name[token]) > 1:
            return "transliteration_collision"
        where = district_key(district(row))
        if self.boundaries.get(where) != 1:
            return "district_unresolved"
        if not self.districts[token]:
            return "outside_mapped_areas"
        if where not in self.districts[token]:
            return "district_disagreement"
        return "intersects_typed" if token == exact else "intersects_untyped"


def summary(path, rows):
    roads = Roads(path)
    return {
        "source": "BBBike Sofia, © OpenStreetMap contributors, ODbL 1.0",
        "objects": roads.objects, "entrances_25m": roads.entrances,
        "road_district": {name: Counter(roads.check(r) for r in group if r["clue"])
                          for name, group in panels(rows).items()},
    }
