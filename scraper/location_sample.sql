-- Interleave markets and distribute the sample across neighborhoods, property types and street hints.
WITH sample AS (
 SELECT o.source,o.external_id,b.canonical_url,
 row_number() OVER (PARTITION BY o.source,b.fields->>'neighborhood',b.fields->>'property_type',
   b.canonical_url ~ '-(ul|bul|bl|pl)-' ORDER BY md5(o.external_id)) AS position
 FROM offers o JOIN offer_observations b ON b.id=o.current_observation
 WHERE o.source IN ('imot','imot_sale') AND o.lifecycle='active' AND o.location IS NULL
), ranked AS (
 SELECT *,row_number() OVER (PARTITION BY source ORDER BY position,md5(canonical_url)) AS n FROM sample
)
SELECT source,external_id,canonical_url FROM ranked WHERE n<=125 ORDER BY n,source;
