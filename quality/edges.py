"""Paired synthetic saved-area challenges, including the reviewer's slope probes.

PostGIS is the reference for filter membership at the stored binary precision.
An independent rational oracle quantifies the remaining sub-resolution effects.
No historical coordinates, approximate tolerances or production data are used.
"""
from fractions import Fraction
import json
import math
import random


def probes():
    rng = random.Random(424242)
    for _ in range(512):
        a, b, c, d = [round(rng.random() * .15, 5) for _ in range(4)]
        ring = [[23.2 + a, 42.6 + b], [23.36 + c, 42.76 + d], [23.56, 42.5]]
        for k in (0, .25, .5, .75, 1):
            lng, lat = [(1-k)*x + k*y for x, y in zip(*ring[:2])]
            yield "vertex" if k in (0, 1) else "slope", ring, lng, lat
    rng = random.Random(310126)
    for group in ("city", "spanning", "near_horizontal", "near_vertical", "negative"):
        for i in range(45):
            ax, ay = 23.1 + rng.uniform(0, .1), 42.4 + rng.uniform(0, .1)
            bx, by = ax + rng.uniform(.01, 1), ay + rng.uniform(.01, 1)
            if group == "negative":
                ax, bx = -ax, -bx
            elif group == "spanning":
                ax, ay, bx, by = -145.2, -26.1, 140.5, 73.75
            elif group == "near_horizontal":
                by = math.nextafter(ay, math.inf)
            elif group == "near_vertical":
                bx = math.nextafter(ax, math.inf)
            cx, cy = bx+.1, ay-.01
            ring = [[ax, ay], [bx, by], [cx, cy]]
            if i % 2:
                ring.reverse()
            if i % 3 == 0:
                ring.append(ring[0])
            k = (.25, .5, .75, rng.random())[i % 4]
            px, py = (1-k)*ax + k*bx, (1-k)*ay + k*by
            for x, y in ((ax, ay), (bx, by), (cx, cy), (px, py)):
                yield group, ring, x, y
            for sign in (-math.inf, math.inf):
                yield group, ring, math.nextafter(px, sign), py
                yield group, ring, px, math.nextafter(py, sign)


def exact_triangle(ring, x, y):
    """For a triangle, all three signed areas have the same sign or are zero."""
    a, b, c = ring[:3]
    x, y = Fraction(x), Fraction(y)
    def side(p, q):
        px, py = map(Fraction, p)
        qx, qy = map(Fraction, q)
        return (qx-px)*(y-py) - (qy-py)*(x-px)
    signs = [side(a, b), side(b, c), side(c, a)]
    return min(signs) >= 0 or max(signs) <= 0


if __name__ == "__main__":
    # Preserve the input numbers through the same JSON -> PostGIS conversion.
    # Return only the boolean decisions. The client generates the same probes.
    data = [dict(idx=i, ring=ring, lng=x, lat=y) for i, (_, ring, x, y) in enumerate(probes())]
    print(f"""SELECT json_agg(ST_Covers(ST_MakeValid(ST_GeomFromGeoJSON(
        jsonb_build_object('type','Polygon','coordinates',jsonb_build_array(ring||jsonb_build_array(ring->0))))),
        ST_Point(lng,lat,4326)) ORDER BY idx)
    FROM jsonb_to_recordset('{json.dumps(data, allow_nan=False)}'::jsonb)
        a(idx integer, ring jsonb, lng float8, lat float8);""")
