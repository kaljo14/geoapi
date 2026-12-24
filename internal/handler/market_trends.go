package handler

// Use historical observations, independent of today's inventory and group winners.
// Compare whole Sofia dates at each portal's last successful scan. Both
// endpoints must have complete membership before applying any property filters.
const marketTrends = `, trend_runs AS MATERIALIZED (
 SELECT id,source,scope_hash,observed_at,(observed_at AT TIME ZONE 'Europe/Sofia')::date AS day,
        (counts->>'total')::int AS total
 FROM ingestion_runs
 WHERE source=ANY(@sources) AND (@source::text='' OR source=@source)
   AND status='complete' AND mode='collect' AND observed_at IS NOT NULL
   AND (@from::timestamptz IS NULL OR observed_at>=@from)
   AND (@through::timestamptz IS NULL OR observed_at<@through)
), trend_dates AS (
 SELECT s.source,
    coalesce((@from::timestamptz AT TIME ZONE 'Europe/Sofia')::date,min(day)) AS first_day,
    coalesce(((@through::timestamptz-interval '1 microsecond') AT TIME ZONE 'Europe/Sofia')::date,
       CASE WHEN @from IS NULL THEN max(day) ELSE (now() AT TIME ZONE 'Europe/Sofia')::date END) AS last_day
 FROM unnest(@sources::text[]) s(source) LEFT JOIN trend_runs r USING(source)
 WHERE @source='' OR s.source=@source GROUP BY s.source
), boundaries AS (
 SELECT DISTINCT ON (source,day) r.* FROM trend_runs r JOIN trend_dates d USING(source)
 WHERE day IN (first_day,last_day) ORDER BY source,day,observed_at DESC,id DESC
), scan_inputs AS (
 SELECT * FROM boundaries WHERE NOT ` + unsupportedHistory + `
)` + scanMembership + `, endpoints AS MATERIALIZED (
 SELECT b.*,c.id IS NOT NULL AS full_scan
 FROM boundaries b LEFT JOIN complete_scans c ON c.id=b.id
), coverage AS MATERIALIZED (
 SELECT d.*,a.id AS first_id,b.id AS last_id,a.observed_at AS first_at,b.observed_at AS last_at,
   CASE WHEN ` + unsupportedHistory + ` THEN 'unsupported'
        WHEN a.id IS NULL OR b.id IS NULL THEN 'missing'
        WHEN a.id=b.id THEN 'single'
        WHEN a.scope_hash<>b.scope_hash THEN 'scope'
        WHEN a.full_scan IS NOT TRUE OR b.full_scan IS NOT TRUE THEN 'sparse'
        WHEN EXISTS (SELECT FROM trend_runs r WHERE r.source=d.source AND r.day BETWEEN first_day AND last_day
                     AND r.scope_hash<>a.scope_hash) THEN 'scope' END AS gap,
   last_day-first_day+1-(SELECT count(DISTINCT r.day) FROM trend_runs r
     WHERE r.source=d.source AND r.day BETWEEN first_day AND last_day) AS missing_days
 FROM trend_dates d
 LEFT JOIN endpoints a ON a.source=d.source AND a.day=first_day
 LEFT JOIN endpoints b ON b.source=d.source AND b.day=last_day
), eligible AS NOT MATERIALIZED (
 SELECT o.source,o.run_id,o.external_id,o.fields,neighborhood AS district
 FROM scan_members o ` + historicalListings + `
 WHERE neighborhood<>'' AND ` + marketPropertyFilters + `
), paired AS (
 SELECT c.source,a.external_id,a.fields AS old_values,b.fields AS new_values,a.district
 FROM coverage c JOIN eligible a ON a.run_id=c.first_id AND a.source=c.source
 JOIN eligible b ON b.run_id=c.last_id AND b.source=c.source AND b.external_id=a.external_id AND b.district=a.district
 WHERE c.gap IS NULL
), matched AS MATERIALIZED (
 SELECT source,external_id,district,
   100*((new_values->>'price_eur')::numeric/(old_values->>'price_eur')::numeric-1) AS net
 FROM paired e
 WHERE coalesce(old_values->>'currency','EUR')='EUR'
   AND NOT coalesce((old_values->>'price_from')::boolean,false)
   AND (old_values->>'price_eur')::numeric>0 AND (new_values->>'price_eur')::numeric>0
   AND ` + comparableTerms + `
), edits AS (
 SELECT m.source,m.external_id,bool_or(e.transition IN ('withdrawn','relisted','new')) AS interrupted,
   count(*) FILTER (WHERE change<0) AS cuts,count(*) FILTER (WHERE change>0) AS rises
 FROM coverage c JOIN trend_runs r ON r.source=c.source AND r.observed_at>c.first_at AND r.observed_at<=c.last_at
 JOIN offer_events e ON e.run_id=r.id
 JOIN LATERAL (
   SELECT external_id,source FROM offer_observations WHERE id=e.observation_id OFFSET 0
 ) o ON o.source=c.source
 JOIN matched m ON m.source=c.source AND m.external_id=o.external_id
 CROSS JOIN LATERAL (
   SELECT CASE WHEN e.transition='price_changed' AND coalesce(e.old_values->>'currency','EUR')='EUR'
     AND NOT coalesce((e.old_values->>'price_from')::boolean,false)
     AND (e.old_values->>'price_eur')::numeric>0 AND (e.new_values->>'price_eur')::numeric>0
     AND ` + comparableTerms + `
     THEN (e.new_values->>'price_eur')::numeric-(e.old_values->>'price_eur')::numeric END AS change
 ) movement
 WHERE c.gap IS NULL AND e.transition<>'terms_changed'
 GROUP BY m.source,m.external_id
), district_changes AS (
 SELECT source,district,count(*) AS sample,coalesce(sum(cuts),0) AS cuts,coalesce(sum(rises),0) AS rises,
   round((percentile_cont(.5) WITHIN GROUP (ORDER BY net))::numeric,2) AS median_net
 FROM matched LEFT JOIN edits USING(source,external_id)
 WHERE interrupted IS NOT TRUE GROUP BY source,district
), trend_results AS (
 SELECT split_part(c.source,'_',1) AS source,first_day,last_day,first_at,last_at,gap,missing_days,
   coalesce((SELECT jsonb_agg(to_jsonb(d)-'source' ORDER BY sample DESC,district)
     FROM district_changes d WHERE d.source=c.source),'[]'::jsonb) AS districts
 FROM coverage c
)`
