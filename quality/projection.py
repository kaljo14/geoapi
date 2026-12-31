"""Generate a rollback-only database test for the disposable Dec 30 restore.

The historical match ledger records categorical outcomes, not pages. Rebuild
the already matched terms from the snapshot to exercise the actual worker SQL,
migration and view. No new location is inferred, and no public table is updated.
"""
import csv
import json
from pathlib import Path
import sys

from cohorts import final_validation, follow_up, identity_audit, key, read, validation
from metrics import BINARY
from study import bind, latest_checks
from upgrade import SHADOW_REVIEWS

ROOT = Path(__file__).resolve().parents[1]


def expected(ad, fact, field):
    current = ad[field]
    if field == "vat" and current not in BINARY:
        current = None
    if "value" in fact and current not in (None, fact["value"]):
        return {"status": "conflict"}
    return fact


def payload(ad, item):
    if item["result"] != "matched" or key(ad) != key(item) or ad["obs_id"] != item["obs_id"]:
        raise ValueError("unmatched page")
    terms = dict(kind=ad["raw_kind"], district=ad["district"], price=ad["price"], area=ad["area"],
                 rule=item["rule"], floor=item["floor"], vat=item["vat"])
    if "header" in item:
        terms["street_label"] = item["header"]
    if "attributes" in item:
        terms["attributes"] = item["attributes"]
    # The ledger retains categories only. No identifier is inferred here.
    # A separate in-database check below tests the same-observation saved ID.
    signal = dict(rule="imot-property-v3", category=item["page_location"], commercial=terms)
    wanted = {k: expected(ad, item[k], k) for k in ("floor", "vat")}
    if "attributes" in terms:
        wanted["attributes"] = dict(terms["attributes"])
        if wanted["floor"]["status"] == "conflict":
            wanted["attributes"].pop("storeys", None)
    return [*key(ad), ad["obs_id"], ad["url"], item["checked_at"], item["group"],
            json.dumps(signal), json.dumps(wanted), item["ref"].get("street")]


def emit(rows, bound, *, with_api=False):
    data = [payload(r, a) for r in rows if (a := bound.get(key(r))) and a["result"] == "matched"]
    if not data:
        raise ValueError("no matched detail to test")
    # A missing public page or a rejected binding is a negative observation.
    # Transient transport errors stop collection and cannot be ledger rows.
    for r in rows:
        item = bound.get(key(r))
        if item and item["result"] != "matched":
            data.append([*key(r), r["obs_id"], r["url"], item["checked_at"], item["group"],
                         '{"rule":"imot-property-v3","category":"unavailable"}', None, None])
    print(r"""
BEGIN;
-- Deliberately fail if the expected isolated restore isn't selected.
DO $$ BEGIN
 IF current_database()<>'quality' OR (SELECT version FROM public.schema_migrations)<>69
    OR inet_server_addr() IS NOT NULL THEN
   RAISE EXCEPTION 'expected disposable socket-only historical restore';
 END IF;
END $$;
CREATE SCHEMA quality_simulation;
SET LOCAL search_path=quality_simulation,public;
CREATE TABLE checks (
 source text,external_id text,obs_id bigint,url text,observed timestamptz,cohort text,
 signal jsonb,wanted jsonb,ref text,PRIMARY KEY(source,external_id)
);
COPY checks FROM STDIN WITH (FORMAT csv);
""".strip())
    csv.writer(sys.stdout, lineterminator="\n").writerows(data)
    print(r"""\.
-- Move both clocks by the same duration so the test works years later.
CREATE VIEW offers AS SELECT o.source,o.external_id,o.current_observation,
 o.lifecycle,o.location,o.missing_count,o.last_seen+(now()-(SELECT max(observed) FROM checks)) AS last_seen
 FROM public.offers o;
CREATE TABLE listing_location_evidence (LIKE public.listing_location_evidence INCLUDING ALL);
-- The activation hook belongs only to the shadow schema.
CREATE TABLE cadastre_current AS SELECT * FROM public.cadastre_current;
-- The actual upgrade also holds old location claims outside the sampled
-- checks. Include them in the citywide API comparison for every pass.
INSERT INTO listing_location_evidence SELECT e.* FROM public.listing_location_evidence e
 LEFT JOIN checks q USING(source,external_id)
 WHERE q.source IS NOT NULL OR e.evidence->>'category' IN ('building','address','point');
""")
    print(SHADOW_REVIEWS)
    print((ROOT / "migrations/000072_commercial_evidence.up.sql").read_text())
    print("PREPARE store_quality(text,text,bigint,jsonb,text) AS")
    print((ROOT / "internal/handler/store_evidence.sql").read_text().rstrip(";\n") + ";")
    print(r"""
SELECT format('EXECUTE store_quality(%L,%L,%L,%L,%L)',source,external_id,obs_id,signal,url) FROM checks
\gexec
-- Conditional veto test only. For the same observation where both
-- readers reported one building, challenge the new heading against
-- the previously recorded ID. Never presume the later ID is identical.
-- No ID, coordinate or address leaves this transaction.
CREATE TEMP TABLE saved_buildings ON COMMIT DROP AS
 SELECT q.source,q.external_id,q.obs_id,q.url,q.signal,e.evidence->'building' AS prior_id,
        v.detail ? 'street_label' AS before_label
 FROM checks q JOIN public.listing_location_evidence e
   ON (e.source,e.external_id,e.observation_id)=(q.source,q.external_id,q.obs_id)
 JOIN current_commercial_evidence v ON (v.source,v.external_id)=(q.source,q.external_id)
 WHERE e.evidence->>'category'='building' AND e.evidence ? 'building'
   AND q.signal->>'category'='building' AND q.wanted IS NOT NULL;
SELECT format('EXECUTE store_quality(%L,%L,%L,%L,%L)',source,external_id,obs_id,
              signal || jsonb_build_object('building',prior_id),url) FROM saved_buildings
\gexec
DEALLOCATE store_quality;
UPDATE listing_location_evidence e SET
 checked_at=q.observed+(now()-(SELECT max(observed) FROM checks)),
 commercial_checked_at=CASE WHEN q.wanted IS NOT NULL THEN q.observed+(now()-(SELECT max(observed) FROM checks)) END
FROM checks q WHERE (e.source,e.external_id)=(q.source,q.external_id);
SELECT json_build_object('sample','building_challenge','cases',count(*),
 'before',count(*) FILTER(WHERE s.before_label),'after',count(v.detail->>'street_label'),
 'no_heading',count(*) FILTER(WHERE NOT s.before_label),
 'aligned',count(*) FILTER(WHERE e.evidence->>'road_check'='aligned'),
 'type_conflict',count(*) FILTER(WHERE e.evidence->>'road_check'='type_conflict'),
 'name_conflict',count(*) FILTER(WHERE e.evidence->>'road_check'='name_conflict'),
 'unresolved',count(*) FILTER(WHERE e.evidence->>'road_check'='unresolved'),
 'held',count(*) FILTER(WHERE e.evidence->>'category'='conflict'))
FROM saved_buildings s JOIN listing_location_evidence e USING(source,external_id)
LEFT JOIN current_commercial_evidence v USING(source,external_id);
CREATE VIEW compared AS
 SELECT q.cohort,q.wanted,e.detail,q.ref,o.location IS NOT NULL AS pin,
   e.detail IS NOT NULL AND e.observation_id=q.obs_id
    AND e.detail->'floor'=q.wanted->'floor' AND e.detail->'vat'=q.wanted->'vat'
    AND e.detail->'attributes' IS NOT DISTINCT FROM q.wanted->'attributes'
    AND e.detail->'review_only'='true'::jsonb AND e.detail->>'source'='imot_detail'
    AND NOT (e.detail ?| ARRAY['address','building','point','price','area','district']) AS matches
 FROM checks q JOIN offers o USING(source,external_id)
 LEFT JOIN current_commercial_evidence e USING(source,external_id)
 WHERE q.wanted IS NOT NULL;
SELECT json_build_object('sample',coalesce(cohort,'all'),'expected',count(*),
 'visible',count(detail),'matches',count(*) FILTER(WHERE matches),'pins',count(*) FILTER(WHERE pin),
 'displayed_header',count(detail->>'street_label'),
 'numeric_header',count(detail->>'street_dataset'),
 'attribute_rows',count(detail->'attributes'),
 'wrong_header',count(*) FILTER(WHERE detail ? 'street_label' AND detail->>'street_label' IS DISTINCT FROM ref),
 'floor_structured',count(*) FILTER(WHERE detail#>>'{floor,status}'='structured'),
 'floor_text',count(*) FILTER(WHERE detail#>>'{floor,status}'='text'),
 'floor_conflict',count(*) FILTER(WHERE detail#>>'{floor,status}'='conflict'),
 'vat_structured',count(*) FILTER(WHERE detail#>>'{vat,status}'='structured'),
 'vat_conflict',count(*) FILTER(WHERE detail#>>'{vat,status}'='conflict'))
FROM compared GROUP BY GROUPING SETS ((cohort),()) ORDER BY cohort;
DO $$ BEGIN
 IF (SELECT count(*) FROM compared WHERE matches AND NOT pin)<>(SELECT count(*) FROM checks WHERE wanted IS NOT NULL)
    OR EXISTS(SELECT FROM checks q LEFT JOIN listing_location_evidence e USING(source,external_id)
              WHERE wanted IS NULL AND (e.evidence->>'category' IS DISTINCT FROM 'unavailable'
               OR e.commercial IS NOT NULL OR e.observation_id IS DISTINCT FROM q.obs_id))
    OR EXISTS(SELECT FROM compared WHERE detail ? 'street_label' AND detail->>'street_label' IS DISTINCT FROM ref) THEN
   RAISE EXCEPTION 'unexpected worker projection';
 END IF;
END $$;
""")
    if with_api:
        import api
        api.emit(rows, bound)
    print(r"""
UPDATE listing_location_evidence SET checked_at=checked_at+interval '1 second';
DO $$ BEGIN IF EXISTS(SELECT FROM current_commercial_evidence) THEN
  RAISE EXCEPTION 'stale commercial fields survived an old writer'; END IF; END $$;
DROP VIEW compared;
""")
    print((ROOT / "migrations/000072_commercial_evidence.down.sql").read_text())
    print("ROLLBACK;")


if __name__ == "__main__":
    rows = read(sys.argv[1])
    path = Path(sys.argv[2])
    groups = None
    if path.name == "follow-up.jsonl":
        groups = follow_up(rows, path.parent)
    elif path.name == "validation.jsonl":
        groups = validation(rows, read(path.parent / "card-check.jsonl"))
    elif path.name == "final.jsonl":
        groups = final_validation(rows, path.parent)
    elif path.name == "identity.jsonl":
        groups = identity_audit(rows, path.parent)
    if path.is_dir():
        if len(sys.argv) == 4:
            from combined import checked
            emit(rows, checked(rows, path, Path(sys.argv[3])), with_api=True)
        else:
            emit(rows, latest_checks(rows, path), with_api=True)
    else:
        emit(rows, bind(rows, read(path), groups=groups, require_panel=True))
