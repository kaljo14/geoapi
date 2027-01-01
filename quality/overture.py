"""Optional, bounded public reference for testing address matching.

No listing inputs or geocoder. Reads only bounding-box-selected ranges in
the Overture Maps release used by the local map. Keeps typed, single Sofia
street numbers and point coordinates private, without establishment names,
IDs, unit or contact fields. No Places point can locate a listing.
"""
import argparse
from collections import Counter
import csv
from hashlib import sha256
import json
import os
from pathlib import Path
import re
import sys
import tempfile

from address import from_fields, norm

RELEASE = "2026-12-16.0"
SNAPSHOT = "a844a17379c0c8ad25442153bf6a3800a7a866008a268fc9a83861a54bc4e51d"
RECT = (23.14, 42.54, 23.61, 42.86)
BASE = "https://stac.overturemaps.org/" + RELEASE + "/"
FILES = "https://overturemaps-us-west-2.s3.us-west-2.amazonaws.com/release/" + RELEASE + "/"
THEMES = {("addresses", "address"): ["00058"], ("places", "place"): ["00008", "00009"]}
ADDRESS = re.compile(
    r'((?:ул|улица|бул|булевард|пл|площад)(?:\. *| +)["„“«]?[а-я0-9][а-яa-z0-9 .\-]{1,63}["“”»]?)'
    r'(?: *,? +(?:№ *)?| *№ *)([1-9][0-9]{0,3}[а-я]?)')


def intersects(box):
    a, b, c, d = RECT
    return box[0] <= c and box[1] <= d and box[2] >= a and box[3] >= b


def place_key(addresses):
    if not isinstance(addresses, list) or len(addresses) != 1:
        return "multiple_or_absent", None
    data = addresses[0]
    if not isinstance(data, dict) or data.get("country") != "BG":
        return "unbound_country", None
    if norm(data.get("locality") or "") not in ("софия", "гр. софия", "sofia"):
        return "unbound_city", None
    raw = norm(data.get("freeform") or "")
    match = ADDRESS.fullmatch(raw)
    if not match or not from_fields(*match.groups()):
        return "other_format", None
    if re.search(r"\b(?:вход|блок|кв|жк|ет|ап|тел|до|номер|срещу|бул|ул|пл)\b", match[1].split(" ", 1)[-1]):
        return "qualified", None
    return "typed", match.groups()


class PublicReader:
    def __init__(self, client):
        self.client = client
        self.bytes = 0
        self.meta = {}

    def catalog(self, url):
        if not url.startswith(BASE):
            raise ValueError("unexpected STAC host")
        response = self.client.get(url)
        response.raise_for_status()
        return response.json()

    def fetch(self, url, size, start, end):
        if not url.startswith(FILES) or not 0 <= start < end <= size:
            raise ValueError("unexpected public file")
        self.bytes += end - start
        if self.bytes > 24 * 1024 * 1024:
            raise ValueError("reference download exceeded cap")
        with self.client.stream("GET", url, headers={"Range": f"bytes={start}-{end-1}"}) as response:
            if (response.status_code != 206
                    or response.headers.get("Content-Range") != f"bytes {start}-{end-1}/{size}"):
                raise ValueError(f"range unavailable ({response.status_code})")
            body = response.read()
            if len(body) != end - start:
                raise ValueError("incomplete range")
            return body

    def groups(self, asset, theme, part):
        import pyarrow.parquet as pq

        url, size = asset["href"], asset["file:size"]
        if not url.startswith(FILES + "theme=" + theme + "/") or f"/part-{part}-" not in url:
            raise ValueError("unexpected asset")
        footer = self.fetch(url, size, size - 131072, size)
        length = int.from_bytes(footer[-8:-4], "little") + 8
        if length > len(footer):
            footer = self.fetch(url, size, size - length, size - len(footer)) + footer
        with tempfile.TemporaryFile() as f:
            f.write(b"PAR1")
            f.seek(size - len(footer))
            f.write(footer)
            f.flush()
            pf = pq.ParquetFile(f)
            meta = {"groups": pf.num_row_groups, "selected": [], "footer": sha256(footer).hexdigest()}
            self.meta[theme + "/" + part] = meta
            for i in range(pf.num_row_groups):
                group = pf.metadata.row_group(i)
                cols = [group.column(j) for j in range(group.num_columns)]
                bounds = {c.path_in_schema: c.statistics for c in cols if c.path_in_schema.startswith("bbox.")}
                if not intersects([bounds["bbox.xmin"].min, bounds["bbox.ymin"].min,
                                   bounds["bbox.xmax"].max, bounds["bbox.ymax"].max]):
                    continue
                meta["selected"].append(i)
                if theme == "addresses":
                    raise ValueError("unexpected address coverage, review the new provider first")
                # Only request these fields. No names or contact data.
                selected = ("geometry", "addresses", "sources", "operating_status")
                for field in selected:
                    spans = []
                    for column in cols:
                        if column.path_in_schema.split(".")[0] == field:
                            start = column.dictionary_page_offset or column.data_page_offset
                            spans.append((start, start + column.total_compressed_size))
                    start, end = min(a for a, _ in spans), max(b for _, b in spans)
                    f.seek(start)
                    f.write(self.fetch(url, size, start, end))
                f.flush()
                yield from pf.read_row_group(i, columns=selected).to_pylist()

    def records(self):
        for (theme, name), expected in THEMES.items():
            path = BASE + theme + "/" + name + "/"
            catalog = self.catalog(path + "collection.json")
            links = [l["href"] for l in catalog["links"] if l["rel"] == "item"]
            pairs = zip(links, catalog["extent"]["spatial"]["bbox"][1:], strict=True)
            chosen = [(url, box) for url, box in pairs if intersects(box)]
            if [url for url, _ in chosen] != [path + n + "/" + n + ".json" for n in expected]:
                raise ValueError("unexpected scope")
            for (url, box), part in zip(chosen, expected, strict=True):
                item = self.catalog(url)
                if item["bbox"] != box:
                    raise ValueError("inconsistent bounds")
                yield from self.groups(item["assets"]["aws"], theme, part)


def extract(target):
    import httpx
    import shapely

    if target.resolve().is_relative_to(Path(__file__).resolve().parents[1]) or target.exists():
        raise ValueError("choose a new, private destination outside the repository")
    os.umask(0o077)
    tally, credit, tests = Counter(), Counter(), set()
    a, b, c, d = RECT
    with httpx.Client(timeout=60, follow_redirects=False) as http:
        reader = PublicReader(http)
        for row in reader.records():
            point = shapely.from_wkb(row["geometry"])
            if point.geom_type != "Point" or not (a < point.x < c and b < point.y < d):
                continue
            for item in row["sources"] or []:
                credit[str(item["dataset"]) + " / " + str(item["license"])] += 1
            if row["operating_status"] in ("closed", "permanently_closed", "temporarily_closed"):
                tally["closed"] += 1
                continue
            status, key = place_key(row["addresses"])
            tally[status] += 1
            if key:
                tests.add((*key, point.x, point.y))
    summary = {"release": RELEASE, "bbox": RECT, "metadata": reader.meta, "credit": credit,
               "place_count": sum(tally.values()), "status": tally, "unique_tests": len(tests)}
    with target.open("x", encoding="utf-8") as file:
        print(json.dumps(summary, sort_keys=True), file=file)
        for entry in sorted(tests):
            print(json.dumps(entry, ensure_ascii=False), file=file)
    print(json.dumps(summary, ensure_ascii=False, indent=2))


def validated(path):
    # Pin both the metadata that can leave the private directory and
    # every byte used in the psql COPY stream. Never echo arbitrary data.
    raw = path.read_bytes()
    if sha256(raw).hexdigest() != SNAPSHOT:
        raise ValueError("unrecognised Places extract")
    header, *lines = raw.splitlines()
    summary = json.loads(header)
    if summary["release"] != RELEASE or tuple(summary["bbox"]) != RECT:
        raise ValueError("wrong reference")
    records = [json.loads(line) for line in lines]
    if len(records) != summary["unique_tests"] or not records:
        raise ValueError("incomplete point reference")
    return summary, records


def spatial(path):
    """Test strict point containment without passing geometry to the matcher."""
    _, records = validated(path)
    print("""BEGIN;
CREATE TEMP TABLE points (n int, road text, house text, x double precision, y double precision) ON COMMIT DROP;
COPY points FROM STDIN WITH (FORMAT CSV);""")
    csv.writer(sys.stdout, lineterminator="\n").writerows((i, *r) for i, r in enumerate(records))
    print(r"\.")
    print(r"""
SELECT json_build_array('place',p.road,p.house,location_street(p.road||' №'||p.house),ARRAY(
 SELECT b.building_id FROM cadastre_current c JOIN cadastre_buildings b USING(dataset_id)
 WHERE ST_Contains(b.geom,ST_Point(p.x,p.y,4326))
 ORDER BY b.building_id LIMIT 2))
FROM points p ORDER BY n;
ROLLBACK;""")


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    group = cli.add_mutually_exclusive_group(required=True)
    group.add_argument("--download", type=Path, help="opt in to a fixed public reference download")
    group.add_argument("--sql", type=Path, help="offline reference into temporary PostGIS tables")
    group.add_argument("--summary", type=Path, help="verified aggregate metadata only")
    args = cli.parse_args()
    if args.download:
        extract(args.download)
    elif args.summary:
        print(json.dumps(validated(args.summary)[0], sort_keys=True, indent=2))
    else:
        spatial(args.sql)
