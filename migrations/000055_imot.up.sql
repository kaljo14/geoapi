INSERT INTO sources(source,owner_name,allowed_scope,fetch_policy,parser_version,expected_cadence)
VALUES ('imot','GeoPulse','https://www.imot.bg/obiavi/naemi/grad-sofiya','All Sofia city rentals','imot-v1','3 hours'),
       ('imot_sale','GeoPulse','https://www.imot.bg/obiavi/prodazhbi/grad-sofiya','All Sofia city sales','imot_sale-v1','3 hours')
ON CONFLICT (source) DO NOTHING;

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
           nullif(b.fields->>'area_sqm','')::numeric,false,(b.fields->>'area_max_sqm')::numeric,
           coalesce((b.fields->>'price_from')::boolean,false),b.fields->>'vat',b.canonical_url
    FROM relevant r JOIN offer_observations b ON b.id=r.observation_id
    WHERE b.source IN ('address','bgproperties','home2u','imoti','imot')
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

CREATE OR REPLACE VIEW sale_history AS
WITH samples AS (
 SELECT b.source,b.external_id::bigint AS offer_id,b.observed_at,
        (b.fields->>'price_eur')::numeric AS price_eur,
        nullif(b.fields->>'area_sqm','')::numeric AS area_sqm,
        (b.fields->>'area_max_sqm')::numeric AS area_max_sqm,
        coalesce((b.fields->>'price_from')::boolean,false) AS price_from,
        b.fields->>'vat' AS vat,b.canonical_url AS url
 FROM offer_observations b
 WHERE b.source IN ('address_sale','bgproperties_sale','home2u_sale','imoti_sale','imot_sale')
 AND EXISTS (SELECT FROM offer_events e WHERE e.observation_id=b.id
             AND e.transition IN ('new','price_changed','terms_changed','relisted'))
)
SELECT *, CASE WHEN NOT price_from AND area_max_sqm IS NULL
               THEN round(price_eur/nullif(area_sqm,0),2) END AS price_per_sqm,
       false AS baseline
FROM samples;
