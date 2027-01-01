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


def label_parts(road):
    named = street(road)
    if named:
        return (road_slug(named[0]), road_slug(named[1])), named[1]
    named = street("ул. " + road)
    if named:
        return (None, road_slug(named[1])), named[1]  # OSM states no type.
    return None, None


class Roads:
    def __init__(self, path):
        self.by_name = defaultdict(set)
        self.districts = defaultdict(set)
        self.boundaries = {}
        self.entrances = {}
        self.objects = {}
        self.alternatives = defaultdict(list)
        with Path(path).open(encoding="utf-8") as file:
            for line in file:
                source, *data = json.loads(line)
                if source == "osm_road":
                    road, regions = data
                    token, name = label_parts(road)
                    if token:
                        self.by_name[token].add(name)
                        self.districts[token].update(r for r in regions if r)
                elif source == "osm_alternative":
                    label, valid, size, names = data
                    road_keys = {label_parts(n)[0] for n in names or ()} - {None}
                    self.alternatives[label].append((valid, size, road_keys))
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


def alternative_areas(roads, rows):
    """Negative controls include broad administrative areas. Never assign one."""
    diagnostics = {}
    for label, geometries in roads.alternatives.items():
        target = re.sub(r"^(?:Район |кв\. |ж\.к\. )", "", label)
        if target == "Нови Искър":
            target = "гр. Нови Искър"
        checks = [r for r in rows if not r["pin"] and district(r) == norm(target)]
        valid = len(geometries) == 1 and geometries[0][0]
        result = dict(ads=len(checks), clues=sum(bool(r["clue"]) for r in checks), unique_valid=valid)
        if valid:
            _, size, inside = geometries[0]
            states = Counter()
            for r in checks:
                hint = r["clue"]
                if hint:
                    token = (hint["kind"], hint["name"])
                    if not roads.by_name.get(token):
                        token = (None, hint["name"])
                    if len(roads.by_name.get(token, ())) != 1:
                        states["unresolved"] += 1
                    else:
                        states["intersects" if token in inside else "outside"] += 1
            result.update(area_km2=size, compatibility=states)
        diagnostics[label] = result
    return diagnostics


def summary(path, rows):
    roads = Roads(path)
    return {
        "source": "BBBike Sofia, © OpenStreetMap contributors, ODbL 1.0",
        "objects": roads.objects, "entrances_25m": roads.entrances,
        "alternate_areas_not_applied": alternative_areas(roads, rows),
        "road_district": {name: Counter(roads.check(r) for r in group if r["clue"])
                          for name, group in panels(rows).items()},
    }
