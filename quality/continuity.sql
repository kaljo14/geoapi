-- One source history per active, grouped commercial offer. Only stored
-- observations up to and including that exact observation, never repeated
-- memberships or a newer row sharing the same portal ID. Do not export URLs,
-- free text or coordinates. Ordinal references are local to the same ID.
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL TIME ZONE 'UTC';
SET LOCAL statement_timeout = '120s';
WITH wanted AS MATERIALIZED (
  SELECT b.id,b.source,b.external_id,b.observed_at FROM offer_observations b
  JOIN offers o ON o.current_observation=b.id AND b.source=o.source AND b.external_id=o.external_id
  WHERE b.id=ANY(ARRAY[:ids]::bigint[]) AND o.lifecycle='active'
), observations AS MATERIALIZED (
  SELECT w.id AS target,b.id,b.source,b.external_id,b.observed_at,
    b.fields->'floor' AS level,b.fields->>'vat' AS vat,b.geo_source,
    -- Within-listing ordinals allow a stability test, not reconstruction.
    dense_rank() OVER (PARTITION BY w.id ORDER BY b.canonical_url,b.fields->>'property_type',
      b.fields->>'neighborhood',b.fields->>'area_sqm',b.fields->>'area_max_sqm',
      b.fields->>'currency',b.fields->>'transaction',b.fields->>'period',
      coalesce(b.fields->>'price_from','false'),b.fields->>'price_eur',b.fields->>'price_usd') AS terms,
    CASE WHEN b.fields->>'lat' IS NOT NULL AND b.fields->>'lng' IS NOT NULL THEN
      dense_rank() OVER (PARTITION BY w.id ORDER BY (b.fields->>'lat')::numeric,(b.fields->>'lng')::numeric) END AS pos,
    CASE WHEN b.source='address' THEN
      dense_rank() OVER (PARTITION BY w.id ORDER BY CASE WHEN b.source='address' THEN b.fields-'floor' END,
                         b.published_at,b.quality,b.geo_source,b.canonical_url) END AS except_floor
  FROM wanted w JOIN offer_observations b
    ON b.source=w.source AND b.external_id=w.external_id AND b.observed_at<=w.observed_at
  JOIN ingestion_runs r ON r.id=b.run_id AND r.status='complete' AND r.source=b.source AND r.observed_at=b.observed_at
)
SELECT json_build_array(target,id,source,external_id,observed_at,level,vat,geo_source,terms,pos,except_floor)
FROM observations ORDER BY target,observed_at,id;
COMMIT;
