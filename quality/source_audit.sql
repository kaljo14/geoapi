-- In projection.py's isolated transaction. Compare the historical worker
-- opportunity to the matched page sample. No claims of actual backfill.
WITH clock AS (
 SELECT max(checked_at) AS time FROM public.offer_galleries WHERE source IN ('imot','imot_sale','imot_oblast_sale')
), candidates AS MATERIALIZED (
 SELECT t.*,c.time,detail,
    t.missing_count=0 AND t.location IS NULL AND t.price_eur>0 AND t.area_sqm>0
     AND NOT t.price_from AND t.area_max_sqm IS NULL AND t.fields->>'transaction'=t.market
     AND t.fields->>'period'=CASE WHEN t.market='rent' THEN 'month' ELSE 'total' END
     AND t.fields->>'currency'='EUR' AS eligible,
    g.retry_at IS NULL OR g.retry_at<=c.time OR o.last_changed>g.checked_at AS due,
    g.retry_at <= c.time+interval '24 hours' AS soon,
    g.retry_at <= c.time+interval '72 hours' AS three_days,
    e.observation_id=t.current_observation AS bound,
    e.checked_at BETWEEN c.time-interval '7 days' AND c.time
     AND t.last_seen BETWEEN c.time-interval '7 days' AND c.time AS fresh,
    coalesce(e.evidence->>'category','none') NOT IN ('unavailable','none') AS readable,
    b.content_hash=p.content_hash AND b.canonical_url=p.canonical_url AS same_core,
    b.fields=p.fields AS identical,
    b.fields-'image_urls'-'image_url'-'reposts'=p.fields-'image_urls'-'image_url'-'reposts' AS only_media,
    b.fields->>'image_url' IS NOT DISTINCT FROM p.fields->>'image_url' AS cover_agrees,
    b.fields->'image_urls' IS NULL AND jsonb_array_length(p.fields->'image_urls')>0 AS added_photos
 FROM targets t CROSS JOIN clock c
 JOIN public.offers o USING(source,external_id)
 LEFT JOIN public.offer_galleries g USING(source,external_id)
 LEFT JOIN public.listing_location_evidence e USING(source,external_id)
 LEFT JOIN quality_simulation.current_commercial_evidence a USING(source,external_id)
 LEFT JOIN public.offer_observations b ON b.id=e.observation_id
 JOIN public.offer_observations p ON p.id=o.current_observation
 WHERE t.source IN ('imot','imot_sale')
), cohorts AS (
 SELECT market AS scope,* FROM candidates UNION ALL SELECT 'pilot',* FROM candidates WHERE pilot
), windows AS (
 SELECT *,eligible AND bound AND fresh AND readable AS in_window,
   eligible AND NOT bound AND same_core AS stale FROM cohorts
)
SELECT json_build_object('sample','schedule_'||scope,'time',max(time),'rows',count(*),
 'eligible',count(*) FILTER(WHERE eligible),'current_fresh',count(*) FILTER(WHERE in_window),
 'stale_same_core',count(*) FILTER(WHERE stale),
 'stale_identical',count(*) FILTER(WHERE stale AND identical),
 'stale_media_only',count(*) FILTER(WHERE stale AND only_media AND NOT identical),
 'stale_photo_array_added',count(*) FILTER(WHERE stale AND added_photos),
 'stale_cover_changed',count(*) FILTER(WHERE stale AND NOT cover_agrees),
 'stale_no_refresh',count(*) FILTER(WHERE stale AND NOT due),
 'due',count(*) FILTER(WHERE eligible AND due),
 'due_in_24h',count(*) FILTER(WHERE eligible AND (due OR soon)),
 'due_in_72h',count(*) FILTER(WHERE eligible AND (due OR three_days)),
 'observed_later',count(detail),'window_observed_later',count(detail) FILTER(WHERE in_window),
 'window_new_floors',count(*) FILTER(WHERE in_window AND floor IS NULL AND detail#>>'{floor,status}'='structured'),
 'window_new_vat',count(*) FILTER(WHERE in_window AND vat='unknown' AND detail#>>'{vat,status}'='structured'))
FROM windows GROUP BY scope ORDER BY scope;

-- Is there any exact cross-portal media reference? No downloads or image
-- similarity assumptions. Even equality would require human verification.
WITH media AS MATERIALIZED (
 SELECT DISTINCT source,external_id,reference FROM (
   SELECT source,external_id,fields->>'image_url' AS reference FROM targets
   UNION ALL
   SELECT source,external_id,jsonb_array_elements_text(fields->'image_urls') FROM targets
   UNION ALL
   SELECT t.source,t.external_id,coalesce(g.image_prefix,'')||item
   FROM targets t JOIN public.offer_galleries g USING(source,external_id)
   CROSS JOIN LATERAL jsonb_array_elements_text(g.image_urls) item
   WHERE t.canonical_url=g.canonical_url
 ) refs WHERE nullif(reference,'') IS NOT NULL
), grouped AS (
 SELECT reference,count(DISTINCT split_part(source,'_',1)) AS portals,count(*) AS listings FROM media GROUP BY reference
)
SELECT json_build_object('sample','other_evidence','sources_with_media',
 (SELECT count(DISTINCT (source,external_id)) FROM media),
 'unique_media',count(*),'shared_media',count(*) FILTER(WHERE listings>1),
 'cross_portal_media',count(*) FILTER(WHERE portals>1),
 'grouped',(SELECT count(*) FROM targets WHERE property_group IS NOT NULL),
 'location_reviews',(SELECT count(*) FROM public.listing_location_reviews r JOIN targets t USING(source,external_id)),
 'releases',(SELECT count(*) FROM public.listing_location_releases),
 'rental_reviews',(SELECT count(*) FROM public.rental_reviews r JOIN targets t USING(source,external_id)))
FROM grouped;
