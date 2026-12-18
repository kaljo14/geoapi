INSERT INTO sources(source,owner_name,allowed_scope,fetch_policy,parser_version,expected_cadence)
SELECT portal || '_sale','GeoPulse',url,'Sofia apartment sale catalogues',portal || '_sale-v1','3 hours'::interval
FROM (VALUES
 ('address','https://address.bg/sale/sofia/l4451?estateTypes=2,3,4,5,12,17,18'),
 ('bgproperties','https://www.bulgarianproperties.com/Apartments_in_the_town_of_Sofia/index.html'),
 ('home2u','https://home2u.bg/en/studio-apartments-in-sofia/')
) AS catalogues(portal,url) ON CONFLICT (source) DO NOTHING;

CREATE VIEW sale_history AS
WITH samples AS (
 SELECT b.source,b.external_id::bigint AS offer_id,b.observed_at,
        (b.fields->>'price_eur')::numeric AS price_eur,
        nullif(b.fields->>'area_sqm','')::numeric AS area_sqm,
        (b.fields->>'area_max_sqm')::numeric AS area_max_sqm,
        coalesce((b.fields->>'price_from')::boolean,false) AS price_from,
        b.fields->>'vat' AS vat,b.canonical_url AS url
 FROM offer_observations b
 WHERE b.source IN ('address_sale','bgproperties_sale','home2u_sale')
 AND EXISTS (SELECT FROM offer_events e WHERE e.observation_id=b.id
             AND e.transition IN ('new','price_changed','terms_changed','relisted'))
)
SELECT *, CASE WHEN NOT price_from AND area_max_sqm IS NULL
               THEN round(price_eur/nullif(area_sqm,0),2) END AS price_per_sqm,
       false AS baseline
FROM samples;
