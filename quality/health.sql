-- Complete scans only. Treat a short manifest as a gap even if the run succeeded.
-- Resolve every reused ID back to its own earlier complete observation.
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL TIME ZONE 'UTC';
SET LOCAL statement_timeout='240s';
SET LOCAL work_mem='64MB';
SELECT json_build_object('type','scope','schema',(SELECT version FROM schema_migrations),
 'runs',count(*),'archives',count(artifact_ref),
 'observations',(SELECT count(*) FROM offer_observations),
 'address_text',(SELECT count(*) FROM offer_observations WHERE nullif(trim(fields->>'address_text'),'') IS NOT NULL),
 'descriptions',(SELECT count(*) FROM offer_observations WHERE nullif(trim(fields->>'description'),'') IS NOT NULL))
FROM ingestion_runs;
SELECT to_regclass('scan_reused_observations') IS NOT NULL AS have_reuse \gset
WITH runs AS MATERIALIZED (
 SELECT i.*, (SELECT sum(n) FROM unnest(page_counts)n) AS manifest
 FROM ingestion_runs i WHERE i.mode='collect' AND i.source IN
 ('address','bgproperties','home2u','imot','imoti','address_sale','bgproperties_sale','home2u_sale','imot_sale','imoti_sale')
), members AS (
 SELECT c.id AS scan,b.external_id,b.id, false AS reused,
   b.source=c.source AND b.observed_at=c.observed_at AS valid
 FROM runs c JOIN offer_observations b ON c.id=b.run_id WHERE c.status='complete'
\if :have_reuse
 UNION ALL
 SELECT c.id,b.external_id,b.id,true,
    b.source=c.source AND p.source=c.source AND p.observed_at<c.observed_at
    AND b.observed_at=p.observed_at AND p.status='complete'
 FROM runs c JOIN scan_reused_observations s ON s.run_id=c.id
 CROSS JOIN LATERAL unnest(s.observation_ids) u(id)
 LEFT JOIN offer_observations b ON b.id=u.id LEFT JOIN ingestion_runs p ON p.id=b.run_id
 WHERE c.status='complete'
\endif
), membership AS (
 SELECT scan,count(*) AS raw,count(*) FILTER (WHERE valid) AS valid,
  count(DISTINCT id) AS ids,count(DISTINCT external_id) FILTER (WHERE valid) AS ads,
  count(*) FILTER (WHERE reused) AS reused
 FROM members GROUP BY scan
)
SELECT json_build_object('type','run','source',c.source,'at',c.started_at,'observed',c.observed_at,
 'state',c.status,'reason',c.error_code,'manifest',c.manifest,'reported',(c.counts->>'total')::int,
 'duration_s',round(extract(epoch FROM c.ended_at-c.started_at)),
 'members',m.raw,'valid',m.valid,'unique',m.ads,'reused',m.reused,
 'reconciled',CASE WHEN c.status='complete' THEN coalesce(c.manifest=m.raw AND m.raw=m.valid
     AND m.valid=m.ids AND m.ids=m.ads AND c.manifest=(c.counts->>'total')::int,false) END)
FROM runs c LEFT JOIN membership m ON m.scan=c.id ORDER BY c.source,c.started_at,c.id;
COMMIT;
