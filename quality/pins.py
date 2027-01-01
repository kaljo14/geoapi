"""Emit SQL only to a private socket. Exercise both inventory queries on one backup.

The winner cohort and raw point identity must agree with snapshot.sql. A browser
pin decision is a reference for filter membership only, never a property label.
"""
import csv
import json
import re
import sys
from pathlib import Path

from cohorts import key, read, shop

import api


def base(text):
    """Expand the baseline string constants. Fail on any unrecognized Go syntax."""
    def piece(name):
        return text.split(f"const {name} = ", 1)[1].split(chr(96), 2)[1]
    chunks = text.split("const marketListingFields = ")[1].split("const marketRentalArchive")[0].split(chr(96))
    if [v.strip() for v in chunks[::2]] != ["", "+ marketCategory +", "+ marketPropertyFilters +", ""]:
        raise ValueError("unexpected market SQL")
    return (piece("marketWinners") + piece("marketBase") + chunks[1] + piece("marketCategory") +
            chunks[3] + piece("marketPropertyFilters") + chunks[5])


def quote(text):
    return "'" + text.replace("'", "''") + "'"


def array(values):
    return "ARRAY[" + ",".join(map(quote, values)) + "]::text[]"


def resolve(sql, handler, market, location=""):
    # All literals below come from the compiled application or this fixture.
    # User records, names and coordinates enter via COPY, never as SQL.
    values = {k: "''" for k in ("district", "type", "vat", "query", "source", "offer", "offerSource")}
    values.update(dict.fromkeys(("max", "min", "rate", "max_area", "min_rate", "min_price",
                                 "polygon", "searchTypes"), "NULL"))
    values.update(
        commercialTypes=array(handler["commercial"]), allowedTypes=array(handler["commercial"]),
        aliases=quote(json.dumps(handler["aliases"], ensure_ascii=False)),
        pinIssues="(SELECT rejected FROM policy)", view="'inventory'",
        sources=array(handler["markets"][market]), location=quote(location),
        watched="TRUE" if not location else "FALSE", stars="ARRAY[]",
        searches=quote('[{"polygon":[[22,42],[25,42],[25,43.5],[22,43.5]]}]'))
    sql = sql.replace("JOIN offer_observations b ON b.id=o.current_observation", handler["observation"])
    return re.sub(r"@(\w+)", lambda m: values[m[1]], sql)


def timings(handler, before):
    """Local PostGIS only. Exclude one warm-up, alternate order and keep timing out of goldens."""
    print("""
CREATE TEMP TABLE durations(sample int,market text,stage text,elapsed float8);
CREATE FUNCTION pg_temp.measure(statement text) RETURNS float8 LANGUAGE plpgsql AS $$
DECLARE plan json;
BEGIN
 EXECUTE 'EXPLAIN (ANALYZE, TIMING OFF, SUMMARY ON, FORMAT JSON) '||statement INTO plan;
 RETURN (plan->0->>'Execution Time')::float8;
END $$;
""")
    for market in ("rent", "sale"):
        tests = {"candidates": resolve(handler["candidates"], handler, market)}
        for stage, sql in (("before", before), ("after", handler["base"])):
            tests[stage] = (resolve(sql, handler, market, "mapped") +
                            " SELECT count(*) FROM filtered WHERE lifecycle='active'")
        for n in range(10):
            for stage in list(tests)[::1 if n % 2 else -1]:
                print(f"INSERT INTO durations VALUES ({n},'{market}','{stage}',pg_temp.measure({quote(tests[stage])}));")
    print("""
SELECT market,stage,round(percentile_cont(.5) WITHIN GROUP (ORDER BY elapsed)::numeric,2) AS median_ms,
 round(max(elapsed)::numeric,2) AS max_ms
 FROM durations WHERE sample>0 GROUP BY market,stage ORDER BY market,stage;
ROLLBACK;""")


def emit(path, *, measure=False):
    rows = read(path)
    handler = api.expressions(api.points(rows))
    pins = api.decisions(rows, handler)
    folder = api.ROOT / "internal/handler"
    projection = (folder / "commercial_pins.go").read_text().split("const screenedLocations = ")[1].split(chr(96))[1]
    current = (folder / "market_views_sql.go").read_text().replace("` + screenedLocations + `", projection)
    if base(current) != handler["base"]:
        raise ValueError("compiled market query differs from expansion")
    before = base(api.legacy("market_views_sql"))
    print(r"""
BEGIN;
SET LOCAL jit=off;
SET LOCAL max_parallel_workers_per_gather=0;
DO $$ BEGIN IF inet_server_addr() IS NOT NULL OR current_database() NOT IN ('quality','early','prior')
 THEN RAISE EXCEPTION 'expected disposable socket-only historical restore'; END IF; END $$;
SELECT to_regclass('located_offers') IS NULL AS needs_view \gset
\if :needs_view
CREATE TEMP VIEW located_offers AS SELECT *,NULL::text AS location_rule FROM public.offers;
\endif
CREATE TEMP TABLE saved(id text PRIMARY KEY,market text,pilot boolean,district text,
 lng float8,lat float8,rejection text);
COPY saved FROM STDIN WITH (FORMAT csv);""")
    csv.writer(sys.stdout, lineterminator="\n").writerows(
        [":".join(key(r)), r["market"], shop(r), r["district"], r["lng"], r["lat"], pins.get(key(r)) or None]
        for r in rows)
    print(r"\.")
    print("CREATE TEMP TABLE candidates(id,district,lng,lat) AS " +
          " UNION ALL ".join(resolve(handler["candidates"], handler, m) for m in handler["markets"]) + ";")
    aliases = quote(json.dumps(handler["aliases"], ensure_ascii=False))
    print(f"""
DO $$ BEGIN
 IF EXISTS(SELECT FROM saved s LEFT JOIN candidates c USING(id) WHERE s.lat IS NOT NULL
   AND (c.id IS NULL OR c.lng IS DISTINCT FROM s.lng OR c.lat IS DISTINCT FROM s.lat OR
        c.district IS DISTINCT FROM coalesce({aliases}::jsonb->>lower(trim(s.district)),trim(s.district),'')))
 THEN RAISE EXCEPTION 'candidate projection differs from stored points'; END IF;
END $$;
CREATE TEMP TABLE policy AS SELECT coalesce(jsonb_object_agg(id,rejection),'{{}}'::jsonb) AS rejected
 FROM saved WHERE rejection IS NOT NULL;
CREATE TEMP TABLE inventory(stage text,id text,section text,lng float8,lat float8,PRIMARY KEY(stage,id));
CREATE TEMP TABLE areas(stage text,market text,members int,wrong int,malformed boolean);
""")
    if measure:
        timings(handler, before)
        return
    for stage, sql in (("before", before), ("after", handler["base"])):
        for market in ("rent", "sale"):
            for section in ("mapped", "unplaced"):
                print(f"""INSERT INTO inventory {resolve(sql, handler, market, section)}
 SELECT '{stage}',source||':'||external_id,'{section}',ST_X(location),ST_Y(location)
 FROM filtered WHERE lifecycle='active';""")
            # A malformed polygon used to break the entire request, including
            # otherwise valid results. Only catch that specific legacy error.
            print(f"""
DO $$ BEGIN
 INSERT INTO areas {resolve(sql, handler, market)}
 SELECT '{stage}','{market}',count(*),count(*) FILTER(WHERE s.id IS NULL OR s.rejection IS NOT NULL),false
 FROM filtered f LEFT JOIN saved s ON s.id=f.source||':'||f.external_id WHERE f.lifecycle='active';
 EXCEPTION WHEN OTHERS THEN
   IF '{stage}'<>'before' OR SQLERRM NOT LIKE '%not sufficiently nested%' THEN RAISE; END IF;
   INSERT INTO areas VALUES ('{stage}','{market}',NULL,NULL,true);
END $$;""")
    print("""
CREATE TEMP VIEW compared AS
 SELECT i.stage,i.section,s.market,s.pilot,s.rejection IS NOT NULL AS blocked,
   s.lat IS NOT NULL AND s.rejection IS NULL AS expected,
   i.lat IS NOT NULL AND (s.lng IS DISTINCT FROM i.lng OR s.lat IS DISTINCT FROM i.lat) AS moved
 FROM inventory i JOIN saved s USING(id);
DO $$ BEGIN
 IF (SELECT count(*) FROM compared) <> (SELECT 2*count(*) FROM saved)
 OR (SELECT count(*) FROM compared) <> (SELECT count(*) FROM inventory)
 OR EXISTS(SELECT FROM compared WHERE moved OR (stage='after' AND (section='mapped')<>expected))
 OR EXISTS(SELECT FROM areas WHERE stage='after' AND (malformed OR wrong>0))
 THEN RAISE EXCEPTION 'unexpected filter result or wrong polygon member'; END IF;
END $$;
WITH summary AS (
 SELECT stage,market,count(*) AS offers,
   count(*) FILTER(WHERE section='mapped') AS mapped,
   count(*) FILTER(WHERE section='unplaced') AS unplaced,
   count(*) FILTER(WHERE section='mapped' AND NOT expected) AS false_mapped,
   count(*) FILTER(WHERE section='unplaced' AND expected) AS false_unplaced,
   count(*) FILTER(WHERE section='mapped' AND pilot) AS pilot_mapped,
   count(*) FILTER(WHERE section='unplaced' AND pilot) AS pilot_unplaced,
   count(*) FILTER(WHERE moved) AS altered
 FROM compared GROUP BY stage,market
)
SELECT json_agg(to_jsonb(d) ORDER BY stage,market)
FROM (SELECT s.*,a.members AS polygon_members,a.malformed AS polygon_error,a.wrong AS polygon_false
      FROM summary s JOIN areas a USING(stage,market)) d;
ROLLBACK;""")


if __name__ == "__main__":
    emit(Path(sys.argv[1]), measure="--timings" in sys.argv[2:])
