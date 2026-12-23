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

// Page by whole Sofia days, not by portal. Budget by advertised inventory
// before reading observations, always allowing the newest day. A sparse
// publication is not a snapshot, even if every stored row matches a filter.
const marketHistory = `WITH runs AS MATERIALIZED (
 SELECT DISTINCT ON (source,day) source,id,scope_hash,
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
), snapshots AS MATERIALIZED (
 SELECT d.day,p.source,r.id,
   CASE WHEN ` + unsupportedHistory + ` THEN 'unsupported'
        WHEN r.id IS NULL THEN 'missing'
        WHEN r.scope_hash<>p.scope_hash THEN 'scope'
        WHEN coalesce(r.total,0)<=0 OR r.total<>(SELECT count(*) FROM offer_observations WHERE run_id=r.id)
          THEN 'sparse' END AS gap
 FROM page d CROSS JOIN portals p LEFT JOIN runs r ON r.source=p.source AND r.day=d.day
), samples AS (
 -- Pool the underlying listings, never the portal medians. A gap on
 -- any selected portal makes the entire daily sample unavailable.
 SELECT day, CASE WHEN @poolHistory::boolean THEN 'all' ELSE source END AS name,
   array_agg(id) AS run_ids, max(gap) AS gap
 FROM snapshots GROUP BY 1,2
), series AS (
 SELECT s.day,split_part(s.name,'_',1) AS source,s.gap,
   CASE WHEN s.gap IS NULL THEN stats.active END AS active,stats.n,stats.low,stats.median,stats.high
 FROM samples s CROSS JOIN LATERAL (
   SELECT count(*) AS active,` + marketRates + `
   FROM offer_observations o ` + historicalListings + `
   WHERE s.gap IS NULL AND o.run_id=ANY(s.run_ids) AND ` + marketPropertyFilters + `
 ) stats
)
 SELECT jsonb_build_object(
   'next_day',(SELECT CASE WHEN min(day)>min(first_day) THEN min(day) END FROM page),
   'history',coalesce((SELECT jsonb_agg(to_jsonb(s) ORDER BY day,source) FROM series s),'[]'::jsonb)
 )`
