"""Generate an offline, single-transaction PostGIS geometry cross-check.

© OpenStreetMap contributors, ODbL 1.0, BBBike Sofia extract. Only object
geometries, road names and house numbers enter a session-local table.
No listing is geocoded. Send stdout only to the isolated restore in replay.sh.
"""
import csv
from hashlib import sha256
from pathlib import Path
import sys

DIGEST = "9ade89a9058c0f50d3f73e682bc80fec5cc49bda99c7565bdcc5fc32a089e2bc"
AREAS = {
    "Район Оборище", "Район Слатина", "Район Нови Искър", "Нови Искър",
    "Район Изгрев", "ж.к. Изгрев", "Медицинска академия", "СПЗ Слатина",
    "СПЗ Модерно предградие", "Район Кремиковци", "кв. Кремиковци", "ж.к. Кремиковци",
    "кв. Овча купел", "ж.к. Овча купел", "Район Овча купел",
}


def generate(pbf, snapshot):
    import osmium
    from cohorts import read, shop
    if sha256(pbf.read_bytes()).hexdigest() != DIGEST:
        raise ValueError("use the pinned local Sofia PBF or explicitly review and rebaseline the new edition")
    print("""BEGIN;
SET LOCAL statement_timeout = '240s';
CREATE TEMP TABLE map_objects (kind text, id bigint, name text, house text, shape text) ON COMMIT DROP;
COPY map_objects FROM STDIN WITH (FORMAT CSV);""")
    writer = csv.writer(sys.stdout, lineterminator="\n")
    factory = osmium.geom.WKTFactory()
    items = (osmium.FileProcessor(str(pbf)).with_locations()
             .with_filter(osmium.filter.KeyFilter("highway", "addr:housenumber", "entrance", "place", "junction")))
    for item in items:
        tags, number = item.tags, item.tags.get("addr:housenumber")
        road = tags.get("addr:street")
        # A named junction alone is not evidence that a square exists.
        square = tags.get("place") == "square" or (
            tags.get("junction") == "yes" and tags.get("name", "").lower().startswith(("пл.", "площад ")))
        if item.is_node() and item.location.valid():
            point = factory.create_point(item)
            if (tags.get("entrance") in ("main", "shop", "yes")
                    and tags.get("access") not in ("private", "no", "customers")):
                writer.writerow(("entrance", item.id, None, None, point))
            if road and number:
                writer.writerow(("node", item.id, road, number, point))
            if square and tags.get("name"):
                writer.writerow(("square", item.id, tags["name"], None, point))
        elif item.is_way():
            if not all(n.location.valid() for n in item.nodes) or len(item.nodes) < 2:
                continue
            if "highway" in tags and "name" in tags:
                writer.writerow(("road", item.id, tags["name"], None, factory.create_linestring(item)))
            if square and tags.get("name"):
                writer.writerow(("square", item.id, tags["name"], None, factory.create_linestring(item)))
            if (road and number and tags.get("building") not in (None, "no")
                    and item.is_closed() and len(item.nodes) >= 4):
                ring = ",".join(f"{n.lon:.7f} {n.lat:.7f}" for n in item.nodes)
                writer.writerow(("building", item.id, road, number, "POLYGON((" + ring + "))"))
    # Alternate-area diagnostic. Unassemblable relations remain missing.
    # Do not repair boundaries, copy a point or substitute a parent district.
    areas = osmium.FileProcessor(str(pbf)).with_locations().with_areas()
    for item in areas.with_filter(osmium.filter.EntityFilter(osmium.osm.AREA)):
        if (item.from_way() or item.tags.get("name") not in AREAS
                or not (item.tags.get("place") or item.tags.get("boundary"))):
            continue
        try:
            shape = factory.create_multipolygon(item)
        except RuntimeError:
            shape = None
        writer.writerow(("outline", item.orig_id(), item.tags["name"], None, shape))
    print(r"\.")
    print("""CREATE TEMP TABLE saved (pilot boolean, lng float8, lat float8) ON COMMIT DROP;
COPY saved FROM STDIN WITH (FORMAT CSV);""")
    for r in read(snapshot):
        if r["pin"]:
            writer.writerow((shop(r), float(r["lng"]), float(r["lat"])))
    print(r"\.")
    print(Path(__file__).with_suffix(".sql").read_text())


if __name__ == "__main__":
    generate(Path(sys.argv[1]), Path(sys.argv[2]))
