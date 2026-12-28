package handler

// Suggestions are for review only. Never change the inventory, borrow
// a pin or combine price histories here.
// Inspect the current rental inventory only for an open, ungrouped shop.
// First check the other portals. Most Imot shops have no possible partner,
// so only check the subject portal for ambiguity if a partner was found.
// A third ad with the same core terms makes the pair ambiguous.
const marketShopDuplicates = `CASE WHEN p.category='Shop' AND p.lifecycle='active'
 AND p.missing_count=0 AND p.property_group IS NULL AND p.price_eur>0
 AND p.price_usd IS NULL AND NOT p.price_from AND p.area_sqm>0 AND p.area_max_sqm IS NULL
 AND p.vat IN ('included','excluded','unknown') AND p.neighborhood<>''
 THEN coalesce((
   WITH same_terms AS NOT MATERIALIZED (
     SELECT o.source,o.external_id,o.first_seen,o.last_seen,o.property_group,b.canonical_url,
            (b.fields->>'floor')::int AS floor,b.fields->>'vat' AS vat
     FROM offers o ` + currentObservationLookup + `
     WHERE o.lifecycle='active' AND o.missing_count=0
       AND b.fields->>'property_type' IN ('Shop','Магазин')
       AND nullif(b.fields->>'area_sqm','')::numeric=p.area_sqm
       AND (b.fields->>'price_eur')::numeric=p.price_eur
       AND b.fields->>'area_max_sqm' IS NULL AND b.fields->>'price_usd' IS NULL
       AND NOT coalesce((b.fields->>'price_from')::boolean,false)
       AND b.fields->>'currency'='EUR' AND b.fields->>'period'='month' AND b.fields->>'transaction'='rent'
       AND @aliases::jsonb->>lower(trim(b.fields->>'neighborhood'))=p.neighborhood
   ), alternatives AS MATERIALIZED (
     SELECT * FROM same_terms WHERE source=ANY(array_remove(@sources::text[],@offerSource::text)) LIMIT 2
   )
   SELECT jsonb_build_array(jsonb_build_object(
     'source',alt.source,'offer_id',alt.external_id::bigint,'url',alt.canonical_url,
     'price_eur',p.price_eur,'area_sqm',p.area_sqm,'vat',alt.vat,'floor',alt.floor,
     'first_seen',alt.first_seen,'scraped_at',alt.last_seen,
     'distance_m',round(metres),'evidence',CASE WHEN metres IS NOT NULL THEN 'nearby_pins'
       WHEN p.floor=alt.floor THEN 'same_floor' ELSE 'same_terms' END))
   FROM alternatives alt JOIN located_offers pin USING(source,external_id)
   CROSS JOIN LATERAL (SELECT ST_DistanceSphere(p.location,pin.location) AS metres) distance
   WHERE CASE WHEN (SELECT count(*) FROM alternatives)=1 THEN (
       SELECT count(*)=1 AND bool_and(external_id=p.external_id)
       FROM (SELECT external_id FROM same_terms WHERE source=@offerSource LIMIT 2) own
     ) ELSE false END
     AND alt.property_group IS NULL AND alt.vat=p.vat
     AND (p.floor IS NULL OR alt.floor IS NULL OR p.floor=alt.floor)
     AND (metres IS NULL OR metres<=100)
 ),'[]'::jsonb) ELSE '[]'::jsonb END`
