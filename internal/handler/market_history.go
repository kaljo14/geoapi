package handler

// Historical observations have neither the reviewed pin nor the current group
// winner. Never substitute today's membership (or silently drop a filter).
const unsupportedHistory = `(@location::text<>'' OR @polygon::text IS NOT NULL OR @watched::boolean)`

// o is an observation, not the current offer. Keep the expressions inline so
// PostgreSQL can elide category, address and alias work for unfiltered reads.
const historicalListings = `
 CROSS JOIN LATERAL (
   SELECT o.fields->>'property_type' AS property_type,o.fields->>'address_text' AS address_text,
     coalesce(@aliases::jsonb->>lower(trim(o.fields->>'neighborhood')),trim(o.fields->>'neighborhood')) AS neighborhood,
     nullif(o.fields->>'area_sqm','')::numeric AS area_sqm,
     nullif(o.fields->>'area_max_sqm','')::numeric AS area_max_sqm,
     (o.fields->>'price_eur')::numeric AS price_eur, o.fields->>'vat' AS vat
 ) listing
 CROSS JOIN LATERAL (
   SELECT ` + marketCategory + ` AS category,
     CASE WHEN NOT coalesce((o.fields->>'price_from')::boolean,false)
       AND area_max_sqm IS NULL AND area_sqm>0 AND price_eur>0
       AND coalesce(o.fields->>'currency','EUR')='EUR' AND o.fields->>'price_usd' IS NULL
       THEN round(price_eur/area_sqm,2) END AS price_per_sqm
 ) metrics`

// Both historical reads provide a small scan_inputs relation with one row per
// selected run. The scan clock belongs to that run, even when the observation
// storing its asking terms was created earlier. Never join to today's offers.
// Keep the indexed observation lookup inside the selected run to avoid a scan
// of the full observation archive for each day.
const scanMembership = `, scan_members AS MATERIALIZED (
 SELECT r.id AS run_id,r.source,o.external_id,o.fields,o.reused
 FROM scan_inputs r LEFT JOIN scan_reused_observations m ON m.run_id=r.id
 CROSS JOIN LATERAL (
   SELECT b.external_id,b.fields,false AS reused
   FROM offer_observations b WHERE b.run_id=r.id AND b.source=r.source
   UNION ALL
   SELECT b.external_id,b.fields,true
   FROM LATERAL (
     SELECT run_id,external_id,fields FROM offer_observations
     WHERE id=ANY(m.observation_ids) AND source=r.source OFFSET 0
   ) b
   JOIN ingestion_runs origin ON origin.id=b.run_id AND origin.source=r.source
     AND origin.status='complete' AND origin.observed_at<r.observed_at
   OFFSET 0
 ) o
 WHERE r.total>0
), scan_sizes AS (
 SELECT run_id,count(*) AS records,count(DISTINCT external_id) AS ads,
        count(*) FILTER (WHERE reused) AS reused
 FROM scan_members GROUP BY run_id
), complete_scans AS (
 SELECT r.id FROM scan_inputs r JOIN scan_sizes s ON s.run_id=r.id
 LEFT JOIN scan_reused_observations m ON m.run_id=r.id
 WHERE s.records=r.total AND s.ads=r.total
   AND s.reused=coalesce(cardinality(m.observation_ids),0)
)`

// Page by whole Sofia days, not by portal. Budget by advertised inventory
// before reading observations, always allowing the newest day. A sparse
// publication is not a snapshot, even if every stored row matches a filter.
const marketHistory = `WITH runs AS MATERIALIZED (
 SELECT DISTINCT ON (source,day) source,id,scope_hash,observed_at,
   (observed_at AT TIME ZONE 'Europe/Sofia')::date AS day,(counts->>'total')::int AS total
 FROM ingestion_runs
 WHERE source=ANY(@sources::text[]) AND (@source::text='' OR source=@source)
   AND status='complete' AND mode='collect' AND observed_at IS NOT NULL
   AND (@from::timestamptz IS NULL OR observed_at>=@from)
   AND (@through::timestamptz IS NULL OR observed_at<@through)
 ORDER BY source,day DESC,observed_at DESC,id DESC
), portals AS (
 SELECT name AS source,(SELECT scope_hash FROM runs WHERE source=name ORDER BY day DESC LIMIT 1) AS scope_hash
 FROM unnest(@sources) name WHERE @source='' OR name=@source
), bounds AS (
 SELECT coalesce((@from AT TIME ZONE 'Europe/Sofia')::date,min(day)) AS first_day,
   least(coalesce(((@through - interval '1 microsecond') AT TIME ZONE 'Europe/Sofia')::date,max(day)),
         nullif(@beforeDay::text,'')::date-1) AS last_day
 FROM runs
), days AS (
 SELECT first_day,last_day-i AS day
 FROM bounds CROSS JOIN generate_series(0,30) i WHERE last_day-i>=first_day
), budget AS (
 SELECT d.day,d.first_day,sum(sum(coalesce(total,0))) OVER (ORDER BY d.day DESC) AS volume
 FROM days d LEFT JOIN runs USING(day) GROUP BY d.day,d.first_day
), page AS MATERIALIZED (
 SELECT * FROM budget WHERE volume<=100000 OR day=(SELECT last_day FROM bounds)
), selected_scans AS MATERIALIZED (
 SELECT d.day,p.source,r.id,r.observed_at,r.total,
   CASE WHEN ` + unsupportedHistory + ` THEN 'unsupported'
        WHEN r.id IS NULL THEN 'missing'
        WHEN r.scope_hash<>p.scope_hash THEN 'scope' END AS gap
 FROM page d CROSS JOIN portals p LEFT JOIN runs r ON r.source=p.source AND r.day=d.day
), scan_inputs AS (
 SELECT * FROM selected_scans WHERE gap IS NULL
)` + scanMembership + `, snapshots AS (
 SELECT s.day,s.id,s.observed_at,CASE WHEN @poolHistory::boolean THEN 'all' ELSE s.source END AS name,
   coalesce(s.gap,CASE WHEN c.id IS NULL THEN 'sparse' END) AS gap
 FROM selected_scans s LEFT JOIN complete_scans c ON c.id=s.id
), samples AS (
 -- Any missing portal invalidates the combined day, including its timestamp.
 SELECT day,name,max(observed_at) AS observed_at,max(gap) AS gap
 FROM snapshots GROUP BY day,name
), rates AS (
 -- Pool the underlying listings, never the portal medians.
 SELECT s.day,s.name,count(*) AS active,count(*) FILTER (WHERE o.reused) AS reused,` + marketRates + `
 FROM snapshots s JOIN scan_members o ON o.run_id=s.id ` + historicalListings + `
 WHERE s.gap IS NULL AND ` + marketPropertyFilters + `
 GROUP BY s.day,s.name
), series AS (
 SELECT s.day,split_part(s.name,'_',1) AS source,s.gap,
   CASE WHEN s.gap IS NULL THEN s.observed_at END AS observed_at,
   CASE WHEN s.gap IS NULL THEN coalesce(r.active,0) END AS active,
   CASE WHEN s.gap IS NULL THEN coalesce(r.reused,0) END AS reused,
   coalesce(r.n,0) AS n,r.low,r.median,r.high
 FROM samples s LEFT JOIN rates r ON s.gap IS NULL AND s.day=r.day AND s.name=r.name
)
 SELECT jsonb_build_object(
   'next_day',(SELECT CASE WHEN min(day)>min(first_day) THEN min(day) END FROM page),
   'history',coalesce((SELECT jsonb_agg(to_jsonb(s) ORDER BY day,source) FROM series s),'[]'::jsonb)
 )`
