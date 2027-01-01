-- Private scan audit. Do not retain URL, description, coordinates or price.
-- Compare the complete stored rows (including media) by a digest across dumps.
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL TIME ZONE 'UTC';
SET LOCAL statement_timeout='240s';
SET LOCAL work_mem='64MB';
SELECT json_build_array('run',r.id,r.source,r.observed_at,r.scope_hash,r.parser_version,
 (SELECT sum(n) FROM unnest(page_counts)n),r.counts,
 encode(sha256(convert_to(to_jsonb(r)::text,'UTF8')),'hex'))
FROM ingestion_runs r WHERE r.status='complete' AND r.mode='collect' AND r.source IN ('imot','imot_sale')
ORDER BY r.source,r.observed_at,r.id;
SELECT json_build_array('direct',b.run_id,b.source,b.observed_at,b.id,b.external_id,
 encode(sha256(convert_to(to_jsonb(b)::text,'UTF8')),'hex'))
FROM offer_observations b WHERE b.source IN ('imot','imot_sale') ORDER BY b.id;
SELECT json_build_array('event',e.run_id,e.observation_id,e.transition)
FROM offer_events e JOIN ingestion_runs r ON r.id=e.run_id
WHERE r.source IN ('imot','imot_sale') AND e.transition IN ('new','relisted','withdrawn')
ORDER BY e.id;
SELECT json_build_array('clock',o.source,o.external_id,o.current_observation,
 o.last_complete_run,o.lifecycle,o.last_seen,o.missing_since,o.missing_count)
FROM offers o WHERE o.source IN ('imot','imot_sale') ORDER BY o.source,o.external_id COLLATE "C";
SELECT to_regclass('scan_reused_observations') IS NOT NULL AS have_reuse \gset
\if :have_reuse
SELECT json_build_array('reuse',x.run_id,x.observation_ids)
FROM scan_reused_observations x JOIN ingestion_runs r ON r.id=x.run_id
WHERE r.source IN ('imot','imot_sale') ORDER BY r.source,r.observed_at,r.id;
\endif
COMMIT;
