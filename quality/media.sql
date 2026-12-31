-- Study existing references only. Send per-URL digests straight to the
-- in-memory scorer. Never fetch media or write the URL or digest to disk.
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout = '120s';
SELECT to_regclass('offer_galleries') IS NOT NULL AS have_gallery \gset
WITH targets AS MATERIALIZED (
  SELECT b.id,b.source,b.external_id,b.canonical_url,b.fields FROM offer_observations b
  JOIN offers o ON o.current_observation=b.id AND b.source=o.source AND b.external_id=o.external_id
  WHERE b.id=ANY(ARRAY[:ids]::bigint[]) AND o.lifecycle='active'
), media AS MATERIALIZED (
  SELECT DISTINCT id,reference
  FROM (
    SELECT id,fields->>'image_url' AS reference FROM targets
    UNION ALL SELECT id,jsonb_array_elements_text(fields->'image_urls') FROM targets
    \if :have_gallery
    UNION ALL
    SELECT t.id,coalesce(g.image_prefix,'')||item
    FROM targets t JOIN offer_galleries g USING(source,external_id)
    CROSS JOIN LATERAL jsonb_array_elements_text(g.image_urls) item
    WHERE t.canonical_url=g.canonical_url
    \endif
  ) refs WHERE nullif(reference,'') IS NOT NULL
), paths AS MATERIALIZED (
  SELECT id,reference,lower(regexp_replace(split_part(split_part(reference,'?',1),'#',1),
    '^(https?:)?//[^/]+/', '', 'i')) AS path FROM media
), names AS MATERIALIZED (
  SELECT id,reference,path,regexp_replace(path,'^.*/','') AS name FROM paths
), stems AS MATERIALIZED (
  SELECT id,reference,path,name,regexp_replace(name,'\.[^.]+$','') AS stem FROM names
)
SELECT json_build_array(t.id,t.source,t.external_id,strpos(s.path,lower(t.external_id)) > 0,(
  SELECT array_agg(encode(sha256(convert_to(nullif(k,''),'UTF8')),'hex') ORDER BY i)
  FROM unnest(ARRAY[s.reference,s.path,s.name,s.stem,regexp_replace(s.stem,'[^0-9]+','','g')])
    WITH ORDINALITY AS arr(k,i)
))
FROM targets t LEFT JOIN stems s ON s.id=t.id;
COMMIT;
