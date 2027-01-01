package handler

// Keep expensive JSON predicates above the current observation lookup.
// Otherwise a selective filter can be applied to every historical snapshot.
const currentListingLookup = "FROM winners o " + currentObservationLookup
const currentObservationLookup = `CROSS JOIN LATERAL (
   SELECT fields,geo_source,canonical_url FROM offer_observations
   WHERE id=o.current_observation OFFSET 0
 ) b`

// Rental shops also need a citywide reference when district evidence is
// thin. Only widen the search for fixed monthly EUR rents. A missing VAT
// label stays in the unknown group and cannot match either known treatment.
const comparableListings = currentListingLookup + `
 WHERE o.lifecycle='active' AND o.missing_count=0
   AND (@source::text='' OR o.source=@source OR (o.source=@offerSource AND o.external_id=@offer))
   AND CASE WHEN @rental::boolean AND b.fields->>'property_type' IN ('Shop','Магазин') THEN
      b.fields->>'currency'='EUR' AND b.fields->>'transaction'='rent' AND b.fields->>'period'='month'
      AND coalesce(b.fields->>'vat','unknown') IN ('included','excluded','unknown')
   ELSE coalesce(@aliases::jsonb->>lower(trim(b.fields->>'neighborhood')),trim(b.fields->>'neighborhood'))=(
      SELECT coalesce(@aliases::jsonb->>lower(trim(obs.fields->>'neighborhood')),trim(obs.fields->>'neighborhood')) FROM offers target
      JOIN offer_observations obs ON obs.id=target.current_observation
      WHERE target.source=@offerSource AND target.external_id=@offer AND target.lifecycle='active'
        AND target.missing_count=0 AND obs.fields->>'neighborhood'<>''
   ) END`

// Use the full active market for the benchmark, independently of the visible
// inventory page. Limit the contributor page only after counting the sample.
const marketComparables = `, eligible AS NOT MATERIALIZED (
 SELECT * FROM categorized
 WHERE lifecycle='active' AND missing_count=0 AND price_per_sqm>0 AND area_sqm>0
   AND price_usd IS NULL AND neighborhood<>'' AND category NOT IN ('','Other','Land')
), subject AS (
 SELECT * FROM eligible WHERE source=@offerSource AND external_id=@offer
), candidates AS MATERIALIZED (
 SELECT p.* FROM eligible p JOIN subject s ON s.category=p.category
 WHERE (@source::text='' OR p.source=@source)
   AND (p.source,p.external_id)<>(s.source,s.external_id)
   AND (s.property_group IS NULL OR s.property_group IS DISTINCT FROM p.property_group)
   AND coalesce(s.vat,'unknown')=coalesce(p.vat,'unknown')
   AND abs(p.area_sqm-s.area_sqm)*100<=s.area_sqm*@band::int
), peers AS MATERIALIZED (
 SELECT p.* FROM candidates p JOIN subject s ON s.neighborhood=p.neighborhood
), peer_rates AS (
 SELECT count(*) AS sample,count(DISTINCT source) AS portals,
   min(last_seen) AS oldest,max(last_seen) AS latest,
   CASE WHEN count(*)>=10 THEN percentile_cont(ARRAY[0.25,0.5,0.75])
     WITHIN GROUP (ORDER BY price_per_sqm) END AS quartiles
 FROM peers
), benchmark AS (
 SELECT *,round(quartiles[2]::numeric,2) AS median FROM peer_rates
), inventory_page AS MATERIALIZED (
 SELECT * FROM peers
 WHERE @afterSource::text='' OR (source,external_id)>(@afterSource,@afterOffer::text)
 ORDER BY source,external_id LIMIT (@limit::int+1)
), cards AS (
 SELECT source,external_id,` + marketCard + ` AS card
 FROM (SELECT * FROM inventory_page ORDER BY source,external_id LIMIT @limit) p
)
 SELECT to_jsonb(meta)||jsonb_build_object(
   'comparison',(SELECT jsonb_build_object(
      'district',neighborhood,'category',category,'area',area_sqm,'vat',coalesce(vat,'unknown'),
      'rate',price_per_sqm,'sample',sample,'latest',latest,'median',median
   ) || CASE WHEN @rental::boolean AND category='Shop' THEN jsonb_build_object(
      'portal_count',portals,'oldest',oldest,
      'p25',round(quartiles[1]::numeric,2),'p75',round(quartiles[3]::numeric,2),
      'delta_pct',round(100*(price_eur/nullif(reference_rent,0)-1),1),
      'median_monthly_eur',reference_rent,
      'monthly_delta_eur',round(price_eur-reference_rent,2),
      'city_sample',(SELECT count(*) FROM candidates),
      'city_median',(SELECT CASE WHEN count(*)>=10 THEN
          round((percentile_cont(.5) WITHIN GROUP (ORDER BY price_per_sqm))::numeric,2) END FROM candidates)
   ) ELSE '{}'::jsonb END FROM subject CROSS JOIN benchmark
     CROSS JOIN LATERAL (SELECT round(median*area_sqm,2) AS reference_rent) rent),
   'offers',coalesce((SELECT jsonb_agg(card ORDER BY source,external_id) FROM cards),'[]'::jsonb),
   'next_offer',CASE WHEN (SELECT count(*) FROM inventory_page)>@limit THEN
     (SELECT jsonb_build_object('after_source',source,'after_offer',external_id)
      FROM cards ORDER BY source DESC,external_id DESC LIMIT 1) END
 ) FROM meta`

// Resolve only an explicitly opened sale ad. A footprint under the pin is
// evidence for review, never a confirmed building or unit.
const saleResolution = `(SELECT jsonb_build_object(
 'version',c.dataset_id,'revision',0,'rejected',0,
 'fingerprint',encode(sha256(convert_to(jsonb_build_array(1,c.dataset_id,o.source,o.external_id,
    o.match_generation,rental_evidence(obs.fields),ST_AsEWKB(o.location))::text,'UTF8')),'hex'),
 'shared',o.location IS NOT NULL AND EXISTS (
   SELECT FROM offers alt WHERE alt.source=ANY(@sources) AND alt.lifecycle='active'
     AND (alt.source,alt.external_id)<>(o.source,o.external_id)
     AND alt.location && o.location AND ST_Equals(alt.location,o.location)),
 'status',CASE WHEN p.category='Land' THEN 'land' WHEN o.location IS NULL THEN 'unlocated'
               WHEN nearby.items IS NULL THEN 'approximate' ELSE 'needs_review' END,
 'candidates',coalesce(nearby.items,'[]'::jsonb))
 FROM located_offers o JOIN offer_observations obs ON obs.id=o.current_observation CROSS JOIN cadastre_current c
 LEFT JOIN LATERAL (
   SELECT jsonb_agg(jsonb_build_object('building_id',building_id,'address',address,
     'covers',covers_pin,'distance',round(metres::numeric,1),'lat',ST_Y(pt),'lng',ST_X(pt))
     ORDER BY covers_pin DESC,metres,building_id) AS items
   FROM (SELECT b.building_id,b.address,ST_Covers(b.geom,o.location) AS covers_pin,
        ST_Distance(b.geom::geography,o.location::geography) AS metres,ST_PointOnSurface(b.geom) AS pt
     FROM cadastre_buildings b WHERE b.dataset_id=c.dataset_id AND p.category<>'Land' AND o.location IS NOT NULL
       AND b.geom && ST_Expand(o.location,0.001)
       AND ST_DWithin(b.geom::geography,o.location::geography,25)
     ORDER BY covers_pin DESC,metres,b.building_id LIMIT 25) candidates
 ) nearby ON true
 WHERE o.source=p.source AND o.external_id=p.external_id AND o.lifecycle='active'
   AND NOT (@pinIssues::jsonb ? (p.source||':'||p.external_id)))`
