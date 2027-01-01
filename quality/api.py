"""Inject compiled API expressions into the isolated, rolled-back worker replay.

The anonymous SQL result never includes IDs, links, district labels or points.
The third-party data stays inside the caller's private directory.
"""
import csv
import json
import os
import subprocess
import sys
import tempfile
from pathlib import Path

from cohorts import key, shop
from controls import BASE, ROOT


def expressions(points=()):
    with tempfile.TemporaryDirectory() as tmp:
        path = Path(tmp) / "points.json"
        path.write_text(json.dumps(points, allow_nan=False))
        output = subprocess.check_output(
            ["go", "test", "-count=1", "-run", "^TestCommercialReplayExpressions$", "-v", "./internal/handler"],
            text=True, cwd=ROOT, env=dict(os.environ, GEOPULSE_EXPORT_COMMERCIAL_SQL="1",
                                         GEOPULSE_PIN_INPUT=str(path), RENTAL_TEST_DATABASE_URL="", INGEST_TEST_PORT=""))
    prefix = "GEOPULSE_SQL "
    report, = [json.loads(s[len(prefix):]) for s in output.splitlines() if s.startswith(prefix)]
    return report


def points(rows):
    return [{k: r[k] for k in ("district", "lng", "lat")} for r in rows if r["pin"]]


def decisions(rows, handler):
    return {key(r): reason for r, reason in zip(
        (r for r in rows if r["pin"]), handler["decisions"] or (), strict=True)}


def legacy(name):
    return subprocess.check_output(["git", "show", f"{BASE}:internal/handler/{name}.go"], cwd=ROOT, text=True)


def emit(rows, bound):
    handler = expressions(points(rows))
    pins = decisions(rows, handler)
    legacy_street = legacy("market_street_clue").split(chr(96))[1]
    chunks = legacy("market_shop_duplicates").split("const marketShopDuplicates = ")[1].split(chr(96))
    if (len(chunks) != 5 or chunks[2].strip() != "+ currentObservationLookup +"
            or handler["observation"] not in legacy("market_comparables")):
        raise ValueError("the baseline lookup changed")
    old_links = chunks[1] + handler["observation"] + chunks[3]

    def links(sql):
        return (sql.replace("@aliases", "(SELECT dict FROM config)")
                .replace("@pinIssues", "(SELECT rejected FROM config)")
                .replace("@sources", "(SELECT portals FROM config)").replace("@offerSource", "p.source"))

    print("""
CREATE TABLE scope(source text,external_id text,obs_id bigint,market text,kind text,pilot boolean,
  attempted boolean,outcome text,is_clue boolean,rejection text,PRIMARY KEY(source,external_id));
COPY scope FROM STDIN WITH (FORMAT csv);""")
    csv.writer(sys.stdout, lineterminator="\n").writerows(
        [*key(r), r["obs_id"], r["market"], r["kind"], shop(r), key(r) in bound,
         bound.get(key(r), {}).get("result"), bool(r["clue"]), pins.get(key(r)) or None] for r in rows)
    print(r"\.")
    aliases = json.dumps(handler["aliases"], ensure_ascii=False).replace("'", "''")
    print(f"""
CREATE TABLE config AS SELECT '{aliases}'::jsonb AS dict,
 (SELECT coalesce(jsonb_object_agg(source||':'||external_id,rejection),'{{}}'::jsonb)
    FROM scope WHERE rejection IS NOT NULL) AS rejected,
 ARRAY['imot','imoti','address','home2u','bgproperties'] AS portals;
CREATE TABLE targets AS
WITH base AS (
 SELECT s.*,o.lifecycle,o.first_seen,o.last_seen,o.current_observation,
   o.missing_count,o.property_group,o.location,b.fields,b.geo_source,b.canonical_url,b.canonical_url AS url,
   b.fields->>'property_type' AS property_type,
   (b.fields->>'price_eur')::numeric AS price_eur,(b.fields->>'price_usd')::numeric AS price_usd,
   coalesce((b.fields->>'price_from')::boolean,false) AS price_from,
   nullif(b.fields->>'area_sqm','')::numeric AS area_sqm,
   nullif(b.fields->>'area_max_sqm','')::numeric AS area_max_sqm,
   b.fields->>'vat' AS vat,(b.fields->>'floor')::integer AS floor,
   coalesce(dict->>lower(trim(b.fields->>'neighborhood')),trim(b.fields->>'neighborhood')) AS neighborhood
 FROM public.located_offers o JOIN public.offer_observations b ON b.id=o.current_observation
 JOIN scope s ON (o.source,o.external_id,o.current_observation)=(s.source,s.external_id,s.obs_id)
 CROSS JOIN config WHERE o.lifecycle='active'
)
SELECT base.*,({handler["category"]}) AS category FROM base;
DO $$ BEGIN
 IF (SELECT count(*) FROM scope)<>(SELECT count(*) FROM targets)
  OR EXISTS(SELECT FROM targets WHERE category IS DISTINCT FROM kind)
  OR (SELECT count(*) FROM targets WHERE category='Shop' AND market='rent')<>(
   SELECT count(*) FROM public.located_offers o JOIN public.offer_observations b ON b.id=o.current_observation
   CROSS JOIN config WHERE o.lifecycle='active' AND o.source=ANY(portals)
   AND b.fields->>'property_type' IN ('Shop','Магазин')) THEN
  RAISE EXCEPTION 'incomplete current cohort, category drift or grouped shop ambiguity';
 END IF;
END $$;
CREATE TABLE streets AS
 SELECT p.market,p.pilot,p.attempted,p.outcome,p.is_clue,
   ({legacy_street}) IS NOT NULL AS old,
   ({handler["street"]}) IS NOT NULL AS current_url,
   ({handler["detail"]}) IS NOT NULL AS with_veto,
   e.detail ? 'street_label' AS direct, e.detail ? 'street_dataset' AS numbered
 FROM targets p LEFT JOIN current_commercial_evidence e USING(source,external_id);
SELECT json_build_object('sample','api_'||coalesce(market,'inventory'),
  'expected',count(*),'old_url',count(*) FILTER(WHERE old),'url',count(*) FILTER(WHERE current_url),
  'diff_from_raw',count(*) FILTER(WHERE is_clue<>current_url),
  'after_recorded_conflict',count(*) FILTER(WHERE with_veto),
  'blocked_unmatched',count(*) FILTER(WHERE current_url AND NOT with_veto AND attempted AND outcome<>'matched'),
  'unmatched_visible',count(*) FILTER(WHERE with_veto AND attempted AND outcome<>'matched'),
  'matched_url',count(*) FILTER(WHERE with_veto AND outcome='matched'),
  'direct',count(*) FILTER(WHERE direct),'numbered',count(*) FILTER(WHERE numbered),
  'with_direct',count(*) FILTER(WHERE with_veto OR direct),
  'pilot_url',count(*) FILTER(WHERE pilot AND with_veto),
  'pilot_with_direct',count(*) FILTER(WHERE pilot AND (with_veto OR direct)))
 FROM streets GROUP BY GROUPING SETS ((market),()) ORDER BY market;
-- Same SELECT for each subject. Only current shops are relevant to
-- either lookup. Project them once to avoid rescanning the full history.
CREATE TABLE comparison AS
WITH offers AS MATERIALIZED (SELECT * FROM targets WHERE category='Shop' AND market='rent'),
 offer_observations AS MATERIALIZED (SELECT current_observation AS id,fields,geo_source,canonical_url FROM offers),
 located_offers AS MATERIALIZED (SELECT * FROM offers),
 current_commercial_evidence AS MATERIALIZED (SELECT * FROM quality_simulation.current_commercial_evidence)
 SELECT source,external_id,pilot,({links(old_links)}) AS previous,({links(handler["duplicates"])}) AS proposed
 FROM offers p;
WITH counted AS (
 SELECT a.*,jsonb_array_length(a.previous) AS old_size,jsonb_array_length(a.proposed) AS new_size,
   (SELECT count(*) FROM comparison x
    WHERE x.source=a.proposed#>>'{{0,source}}' AND x.external_id=a.proposed#>>'{{0,offer_id}}'
      AND x.proposed#>>'{{0,source}}'=a.source AND x.proposed#>>'{{0,offer_id}}'=a.external_id) AS mirrored
 FROM comparison a
)
SELECT json_build_object('sample','api_shops','expected',count(*),
 'before',count(*) FILTER(WHERE old_size>0),'after',count(*) FILTER(WHERE new_size>0),
 'pilot_before',count(*) FILTER(WHERE old_size>0 AND pilot),'pilot_after',count(*) FILTER(WHERE new_size>0 AND pilot),
 'broadened',count(*) FILTER(WHERE new_size>0 AND proposed IS DISTINCT FROM previous),
 'asymmetric',count(*) FILTER(WHERE new_size>0 AND mirrored<>1),
 'multiple',count(*) FILTER(WHERE new_size>1)) FROM counted;
DO $$ BEGIN
 IF EXISTS(SELECT FROM comparison WHERE proposed<>'[]'::jsonb AND proposed IS DISTINCT FROM previous)
 OR EXISTS(SELECT FROM streets WHERE with_veto AND (NOT current_url OR (attempted AND outcome<>'matched'))) THEN
   RAISE EXCEPTION 'unintended upgrade in a review-only guard';
 END IF;
END $$;
""")
    print(Path(__file__).with_name("source_audit.sql").read_text())
