"""How often would a single area hint imply the wrong cadastral unit?

Give the matcher the right building, registered use and a rounded area.
Mask unit identity, number, order and entrance. Never output a candidate.
Tests the assumption that one remaining unit is evidence of identity.
"""
from collections import Counter, defaultdict
from dataclasses import dataclass
from decimal import Decimal, ROUND_HALF_UP
from itertools import groupby
import json
import sys

from address import SECTORS
from metrics import render

RATE = Decimal("0.03")  # cmd/cadastre/review.go
STRESS = Decimal("1.05")
MARGIN = Decimal("0.08")
HALF = Decimal("0.5")


@dataclass(frozen=True, eq=False)
class Unit:
    sector: str | None
    area: Decimal | None
    levels: tuple[int, ...]

    @classmethod
    def parse(cls, sector, area, floors):
        area = Decimal(area) if area is not None else None
        if sector is not None and sector not in SECTORS:
            raise ValueError("unrecognised use")
        if area is not None and not (area.is_finite() and area > 0):
            raise ValueError("invalid unit area")
        return cls(sector, area, tuple(int(f) for f in floors.split(", ")))


def judge(items, target):
    if not items:
        return "none"
    if len(items) > 1:
        return "ambiguous"
    return "same" if items[0] is target else "wrong"


def challenge(units, sector, level, area):
    """Keep unknown-area and multilevel units in the ambiguity check."""
    nearby = [u for u in units if u.area and abs(u.area - area) <= u.area * RATE]
    same_use = [u for u in nearby if u.sector == sector]
    same_level = [u for u in same_use if level in u.levels]
    # A missing floor on the probe or a multi-level candidate cannot
    # become a winner by discarding a competing unit.
    guarded = same_level if len(same_level) == 1 and len(same_level[0].levels) == 1 else []
    cross = (0, 1) if level in (0, 1) else (level,)
    if guarded and any(u is not guarded[0] and any(k in cross for k in u.levels)
                       and (u.area is None or abs(u.area - area) <= u.area * MARGIN)
                       for u in units):
        guarded = []
    # A whole-number area may differ by 0.5 m² even for a small unit.
    # This alternative keeps all compatible competitors, including ones
    # outside the original percentage window. Stress against a +5% claim.
    rounded = [u for u in units if u.sector == sector and level in u.levels and u.area
               and abs(u.area - area) <= max(HALF, u.area * RATE)]
    safe = rounded if len(rounded) == 1 and len(rounded[0].levels) == 1 else []
    if safe and any(u is not safe[0] and any(k in cross for k in u.levels)
                    and (u.area is None or abs(u.area - area) <= u.area * MARGIN + HALF)
                    for u in units):
        safe = []
    return {"area_3pct": nearby, "same_use": same_use, "also_level": same_level, "buffered": guarded,
            "rounded_window": rounded, "rounded_buffer": safe}


def queries(unit):
    """Hold the label fixed. Only perturb the visible probe, never the reference."""
    level, = unit.levels

    def rounded(d):
        return d.to_integral_value(rounding=ROUND_HALF_UP)

    yield "rounded", level, rounded(unit.area)
    yield "plus_5pct", level, rounded(unit.area * STRESS)
    if level in (0, 1):
        yield "swap_" + str(level), 1 - level, rounded(unit.area)


def compare(units, tallies):
    tally = tallies["population"]
    tally["buildings"] += 1
    tally["all_units"] += len(units)
    for target in units:
        if not target.sector:
            continue
        tally["commercial"] += 1
        tally["missing_area"] += target.area is None
        tally["multilevel"] += len(target.levels) != 1
        if target.area is None:
            tally["missing_area_and_multilevel"] += len(target.levels) != 1
            continue
        if len(target.levels) != 1:
            tally["known_area_multilevel"] += 1
            continue
        if target.area < HALF:
            tally["below_rounding_threshold"] += 1
            continue
        tally["probes"] += 1
        for scenario, level, area in queries(target):
            for stage, items in challenge(units, target.sector, level, area).items():
                tallies[scenario + "/" + stage][judge(items, target)] += 1
        # A different database version, subdivision or unregistered
        # conversion may leave no true candidate in the search corpus.
        _, level, area = next(queries(target))
        removed = [item for item in units if item is not target]
        for stage, items in challenge(removed, target.sector, level, area).items():
            tallies["missing_true/" + stage][judge(items, target)] += 1


def run(stream):
    partitions = {key: defaultdict(Counter) for key in ("development", "holdout")}
    previous = 0
    for building, group in groupby(map(json.loads, stream), key=lambda r: r[0]):
        if type(building) is not int or building != previous + 1:
            raise ValueError("unsorted or incomplete building groups")
        previous = building
        batch = list(group)
        holdout, = {r[1] for r in batch}
        if type(holdout) is not bool:
            raise ValueError("unknown fold")
        units = [Unit.parse(*r[2:]) for r in batch]
        if not any(u.sector for u in units):
            raise ValueError("unrelated building")
        compare(units, partitions["holdout" if holdout else "development"])
    if not previous:
        raise ValueError("empty reference")
    total = defaultdict(Counter)
    for part in partitions.values():
        for name, stats in part.items():
            total[name].update(stats)
    return {**partitions, "all": total}


if __name__ == "__main__":
    print(render(run(sys.stdin)), end="")
