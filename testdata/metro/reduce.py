"""Extract a reproducible offline regression fixture from the audited Sofia ZIP."""

import csv
import hashlib
import io
import sys
import zipfile
from collections import defaultdict
from pathlib import Path

SOURCE_SHA256 = "2ff2fd1fa2cc727c2a0a652aec9c324d39feaed4826b7d10021c33613cf0dfc3"
DATE = "20261224"


def rows(source, name):
    with source.open(name + ".txt") as raw:
        yield from csv.DictReader(io.TextIOWrapper(raw, encoding="utf-8-sig", newline=""))


def write(target, name, records):
    records = iter(records)
    first = next(records)
    csv_text = io.StringIO(newline="")
    writer = csv.DictWriter(csv_text, fieldnames=first.keys(), lineterminator="\n")
    writer.writeheader()
    writer.writerow(first)
    writer.writerows(records)
    info = zipfile.ZipInfo(name + ".txt", date_time=(2026, 12, 24, 0, 0, 0))
    info.create_system = 3
    target.writestr(info, csv_text.getvalue().encode(), zipfile.ZIP_DEFLATED, 9)


def extract(source, target):
    active = {r["service_id"]: r for r in rows(source, "calendar_dates")
              if r["date"] == DATE and r["exception_type"] == "1"}
    routes = {r["route_id"]: r for r in rows(source, "routes") if r["route_type"] == "1"}
    trips = {r["trip_id"]: r for r in rows(source, "trips")
             if r["route_id"] in routes and r["service_id"] in active}
    times = defaultdict(list)
    for r in rows(source, "stop_times"):
        if r["trip_id"] in trips:
            times[r["trip_id"]].append(r)

    # Keep one longest trip per directional shape and one real M3 short turn.
    by_shape = defaultdict(list)
    for trip, r in trips.items():
        by_shape[r["shape_id"]].append(trip)
    keep = [max(group, key=lambda t: len(times[t])) for group in by_shape.values()]
    keep.append(min(by_shape["M3_0"], key=lambda t: len(times[t])))
    services = {trips[t]["service_id"] for t in keep}
    stops = {r["stop_id"] for t in keep for r in times[t]}
    shapes = set(by_shape) | {"M1M2_0", "M4M2_1"}
    if len(keep) != 9 or len(stops) != 50:
        raise ValueError("unexpected metro service")

    # Omit nonessential contact fields and unreferenced parent stations.
    info = next(rows(source, "feed_info"))
    write(target, "feed_info", [{k: v for k, v in info.items() if not k.startswith("feed_contact")}])
    write(target, "agency", [{k: v for k, v in next(rows(source, "agency")).items() if k not in ("agency_phone", "agency_email")}])
    write(target, "routes", routes.values())
    write(target, "calendar_dates", (active[key] for key in sorted(services)))
    write(target, "trips", (trips[t] for t in keep))
    write(target, "stop_times", (r for t in keep for r in times[t]))
    write(target, "stops", ({k: v for k, v in r.items() if k not in ("parent_station", "level_id")}
                            for r in rows(source, "stops") if r["stop_id"] in stops))
    write(target, "shapes", (r for r in rows(source, "shapes") if r["shape_id"] in shapes))


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit("usage: python3 reduce.py /path/to/2026-12-24-original.zip")
    path = Path(sys.argv[1])
    if hashlib.sha256(path.read_bytes()).hexdigest() != SOURCE_SHA256:
        sys.exit("the input must be the archived 24 December 2026 Sofia feed")
    destination = Path(__file__).with_name("sofia-20261224.zip")
    with zipfile.ZipFile(path) as src, zipfile.ZipFile(destination, "w") as out:
        extract(src, out)
    print(hashlib.sha256(destination.read_bytes()).hexdigest(), destination)
