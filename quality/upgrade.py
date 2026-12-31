"""Measure migration 72 on a shadow copy of the complete old evidence table.

No portal requests or persistent changes. Recreate migration 61's candidate
view in the shadow schema so it sees the same offers and the copied evidence.
"""
import csv
import json
from pathlib import Path
import sys

import api
from cohorts import key, read, shop

ROOT = Path(__file__).resolve().parents[1]
SQL = ROOT / "migrations"
SHADOW_REVIEWS = """
-- Quarantine the rollback hook, including its identity sequence.
CREATE TABLE listing_location_reviews (LIKE public.listing_location_reviews INCLUDING ALL);
CREATE VIEW latest_location_reviews AS
 SELECT DISTINCT ON (source,external_id) * FROM listing_location_reviews ORDER BY source,external_id,id DESC;
DO $$ BEGIN
 IF 'listing_location_reviews'::regclass='public.listing_location_reviews'::regclass OR
    'latest_location_reviews'::regclass='public.latest_location_reviews'::regclass THEN
   RAISE EXCEPTION 'missing shadow reviews'; END IF;
END $$;"""


def emit(path):
    handler = api.expressions()
    aliases = json.dumps(handler["aliases"], ensure_ascii=False).replace("'", "''")
    baseline = (SQL / "000061_listing_locations.up.sql").read_text()
    candidates = baseline[baseline.index("CREATE VIEW listing_location_candidates AS"):
                          baseline.index("CREATE TABLE listing_location_reviews")]
    print(r"""
BEGIN;
SET LOCAL jit=off;
DO $$ BEGIN
 IF inet_server_addr() IS NOT NULL OR current_database()<>'quality'
    OR (SELECT version FROM public.schema_migrations)<>69 THEN
   RAISE EXCEPTION 'expected disposable socket-only historical restore';
 END IF;
END $$;
CREATE SCHEMA quality_upgrade;
SET LOCAL search_path=quality_upgrade,public;
CREATE TEMP TABLE cohort(source text,external_id text,obs_id bigint,market text,category text,pilot boolean,
 original_clue boolean,PRIMARY KEY(source,external_id));
COPY cohort FROM STDIN WITH (FORMAT csv);""")
    csv.writer(sys.stdout, lineterminator="\n").writerows(
        [*key(r), r["obs_id"], r["market"], r["kind"], shop(r), bool(r["clue"])] for r in read(path))
    print(r"""\.
CREATE TABLE listing_location_evidence (LIKE public.listing_location_evidence INCLUDING ALL);
INSERT INTO listing_location_evidence SELECT * FROM public.listing_location_evidence;
CREATE TABLE cadastre_current AS SELECT * FROM public.cadastre_current;
ANALYZE listing_location_evidence;
ANALYZE cadastre_current;
ANALYZE cohort;""")
    print(SHADOW_REVIEWS)
    print(candidates)
    print("""
CREATE TEMP TABLE original AS SELECT source,external_id,validation,evidence,fingerprint
 FROM public.listing_location_candidates;
DO $$ BEGIN
 IF EXISTS(SELECT FROM original b FULL JOIN listing_location_candidates a USING(source,external_id)
   WHERE b.fingerprint IS DISTINCT FROM a.fingerprint OR b.validation IS DISTINCT FROM a.validation)
 THEN RAISE EXCEPTION 'shadow view differs before upgrade'; END IF;
END $$;""")
    print((SQL / "000072_commercial_evidence.up.sql").read_text())
    print(f"""
CREATE TEMP TABLE clues AS WITH base AS (
 SELECT c.*,o.lifecycle,o.location,o.missing_count,b.canonical_url AS url,
   coalesce('{aliases}'::jsonb->>lower(trim(b.fields->>'neighborhood')),trim(b.fields->>'neighborhood')) AS neighborhood
 FROM cohort c JOIN public.located_offers o USING(source,external_id)
 JOIN public.offer_observations b ON b.id=o.current_observation AND b.id=c.obs_id
)
SELECT market,pilot,original_clue,({handler["street"]}) IS NOT NULL AS raw,
       ({handler["detail"]}) IS NOT NULL AS shown FROM base p;
DO $$ BEGIN
 IF (SELECT count(*) FROM cohort)<>(SELECT count(*) FROM clues)
    OR EXISTS(SELECT FROM clues WHERE original_clue<>raw OR (shown AND NOT raw))
 THEN RAISE EXCEPTION 'upgrade street cohort changed'; END IF;
END $$;""")
    print("""
CREATE TEMP VIEW compare AS
 WITH step AS (
   SELECT b.source,b.external_id,b.validation AS prior,a.validation AS current_state,
     b.fingerprint=a.fingerprint AS unchanged, h.source IS NOT NULL AS commercial,
     a.evidence->>'road_check'='legacy_hold' AS held
   FROM original b FULL JOIN listing_location_candidates a USING(source,external_id)
   LEFT JOIN cohort h USING(source,external_id)
 )
 SELECT count(*) FILTER(WHERE commercial AND prior='pending') AS pending_before,
        count(*) FILTER(WHERE commercial AND current_state='pending') AS pending_after,
        count(*) FILTER(WHERE commercial AND prior='pending' AND held
                          AND current_state='conflicting evidence' AND NOT unchanged) AS holds,
        count(*) FILTER(WHERE NOT commercial AND prior='pending') AS other_pending,
        count(*) FILTER(WHERE NOT commercial AND NOT unchanged) AS other_fingerprints_changed,
        count(*) FILTER(WHERE prior IS NULL OR current_state IS NULL) AS added_or_removed
 FROM step;
CREATE TEMP TABLE upgraded AS SELECT * FROM compare;
-- Simulate an older process replacing its entire claim after the upgrade.
UPDATE listing_location_evidence s SET checked_at=clock_timestamp(), evidence=b.evidence
FROM public.listing_location_evidence b
WHERE (b.source,b.external_id)=(s.source,s.external_id) AND s.evidence->>'road_check'='legacy_hold';
CREATE TEMP TABLE rewritten AS SELECT * FROM compare;
DO $$ BEGIN
 IF EXISTS(SELECT FROM (SELECT * FROM upgraded UNION ALL SELECT * FROM rewritten) AS measured
    WHERE pending_before<>holds OR pending_after<>0 OR other_fingerprints_changed<>0 OR added_or_removed<>0)
 THEN RAISE EXCEPTION 'an old claim remained eligible or a different candidate changed'; END IF;
 IF EXISTS(SELECT FROM listing_location_evidence s FULL JOIN public.listing_location_evidence p
   USING(source,external_id) WHERE s.observation_id IS DISTINCT FROM p.observation_id
   OR (s.evidence - ARRAY['category','prior_category','road_check','road_revision'])
      IS DISTINCT FROM (p.evidence - 'category'))
 THEN RAISE EXCEPTION 'a stored claim or observation was lost'; END IF;
END $$;
SELECT json_build_object('evidence', (SELECT count(*) FROM listing_location_evidence),
 'first_street_counts', (SELECT json_build_object(
   'raw',count(*) FILTER(WHERE raw),'shown',count(*) FILTER(WHERE shown),
   'rent',count(*) FILTER(WHERE shown AND market='rent'),'sale',count(*) FILTER(WHERE shown AND market='sale'),
   'pilot',count(*) FILTER(WHERE shown AND pilot)) FROM clues),
 'changed_rows', (SELECT count(*) FROM listing_location_evidence s JOIN public.listing_location_evidence p
 ON (s.source,s.external_id)=(p.source,p.external_id) WHERE s.evidence<>p.evidence),
 'after_upgrade', (SELECT to_json(u) FROM upgraded u),
 'after_old_worker', (SELECT to_json(r) FROM rewritten r));
ROLLBACK;""")


if __name__ == "__main__":
    emit(sys.argv[1])
