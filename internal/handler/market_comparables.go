package handler

// Keep expensive JSON predicates above the current observation lookup.
// Otherwise a selective filter can be applied to every historical snapshot.
const currentListingLookup = "FROM winners o " + currentObservationLookup
const currentObservationLookup = `CROSS JOIN LATERAL (
   SELECT fields,geo_source,canonical_url FROM offer_observations
   WHERE id=o.current_observation OFFSET 0
 ) b`

const comparableListings = currentListingLookup + `
 WHERE o.lifecycle='active' AND o.missing_count=0
   AND (@source::text='' OR o.source=@source OR (o.source=@offerSource AND o.external_id=@offer))
   AND coalesce(@aliases::jsonb->>lower(trim(b.fields->>'neighborhood')),trim(b.fields->>'neighborhood'))=(
      SELECT coalesce(@aliases::jsonb->>lower(trim(obs.fields->>'neighborhood')),trim(obs.fields->>'neighborhood')) FROM offers target
      JOIN offer_observations obs ON obs.id=target.current_observation
      WHERE target.source=@offerSource AND target.external_id=@offer AND target.lifecycle='active'
        AND target.missing_count=0 AND obs.fields->>'neighborhood'<>''
   )`

// Use the full active market for the benchmark, independently of the visible
// inventory page. Limit the contributor page only after counting the sample.
const marketComparables = `, eligible AS NOT MATERIALIZED (
 SELECT * FROM categorized
 WHERE lifecycle='active' AND missing_count=0 AND price_per_sqm>0 AND area_sqm>0
   AND price_usd IS NULL AND neighborhood<>'' AND category NOT IN ('','Other','Land')
), subject AS (
 SELECT * FROM eligible WHERE source=@offerSource AND external_id=@offer
), peers AS MATERIALIZED (
 -- comparableListings already restricts eligible to the subject's district aliases.
 SELECT p.* FROM eligible p JOIN subject s ON s.category=p.category
 WHERE (@source::text='' OR p.source=@source)
   AND (p.source,p.external_id)<>(s.source,s.external_id)
   AND (s.property_group IS NULL OR s.property_group IS DISTINCT FROM p.property_group)
   AND coalesce(s.vat,'unknown')=coalesce(p.vat,'unknown')
   AND abs(p.area_sqm-s.area_sqm)*100<=s.area_sqm*@band::int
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
      'rate',price_per_sqm,'sample',(SELECT count(*) FROM peers),'latest',(SELECT max(last_seen) FROM peers),
      'median',(SELECT CASE WHEN count(*)>=10 THEN
          round((percentile_cont(.5) WITHIN GROUP (ORDER BY price_per_sqm))::numeric,2) END FROM peers)
   ) FROM subject),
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
 WHERE o.source=p.source AND o.external_id=p.external_id AND o.lifecycle='active')`
