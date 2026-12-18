INSERT INTO sources(source,owner_name,allowed_scope,fetch_policy,parser_version,expected_cadence)
VALUES ('home2u','GeoPulse','https://home2u.bg/en/shops-for-rent-in-sofia/',
 'Sofia shop and office rentals from the English Home2U catalogues','home2u-v1','30 minutes');

CREATE OR REPLACE VIEW rental_history AS
WITH relevant AS (
    SELECT DISTINCT observation_id FROM offer_events
    WHERE transition IN ('new','price_changed','terms_changed','relisted')
), samples AS (
    SELECT source,offer_id,scraped_at AS observed_at,price_eur,area_sqm,true AS baseline,
           NULL::numeric AS area_max_sqm, false AS price_from, 'unknown'::text AS vat,url
    FROM rental_baselines WHERE scraped_at IS NOT NULL
    UNION ALL
    SELECT b.source,b.external_id::bigint,b.observed_at,(b.fields->>'price_eur')::numeric,
           (b.fields->>'area_sqm')::numeric,false,(b.fields->>'area_max_sqm')::numeric,
           coalesce((b.fields->>'price_from')::boolean,false),b.fields->>'vat',b.canonical_url
    FROM relevant r JOIN offer_observations b ON b.id=r.observation_id
    WHERE b.source IN ('address','bgproperties','home2u')
), ordered AS (
    SELECT *,lag(baseline) OVER w AS prior_baseline,
           lag(ROW(price_eur,area_sqm,area_max_sqm,price_from,vat,url)) OVER w AS previous
    FROM samples WINDOW w AS (PARTITION BY source,offer_id ORDER BY observed_at,baseline DESC)
)
SELECT source,offer_id,observed_at,price_eur,area_sqm,area_max_sqm,price_from,vat,url,
       CASE WHEN NOT price_from AND area_max_sqm IS NULL
            THEN round(price_eur/nullif(area_sqm,0),2) END AS price_per_sqm,baseline
FROM ordered
WHERE prior_baseline IS NULL OR prior_baseline OR
      ROW(price_eur,area_sqm,area_max_sqm,price_from,vat,url) IS DISTINCT FROM previous;

CREATE OR REPLACE VIEW rental_inputs AS
 SELECT o.source,o.external_id,o.current_observation,o.location,c.dataset_id,b.fields,
   md5(jsonb_build_array(1,c.dataset_id,o.match_generation,rental_evidence(b.fields),ST_AsEWKB(o.location))::text) fingerprint,
   b.fields->>'property_type'='Парцел/Терен' land,
   o.location IS NOT NULL AND count(*) OVER (PARTITION BY o.source,ST_AsEWKB(o.location))>1 shared
 FROM offers o JOIN offer_observations b ON b.id=o.current_observation CROSS JOIN cadastre_current c
 WHERE o.source IN ('address','bgproperties','home2u') AND o.lifecycle='active';
