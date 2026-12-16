INSERT INTO sources(source,owner_name,allowed_scope,fetch_policy,parser_version,expected_cadence)
VALUES ('bgproperties','GeoPulse','https://www.bulgarianproperties.com/Shops_in_the_town_of_Sofia/index.html',
        'Public Sofia shop catalogue, monthly rentals only. Local Compose scheduling.', 'bgproperties-v1','30 minutes') ON CONFLICT (source) DO NOTHING;

-- Keep the original URLs and timestamps. Do not copy contact or description fields.
CREATE TABLE bgproperties_baseline AS
SELECT property_id AS offer_id, url, property_type, neighborhood, area_sqm, price_eur, floor, scraped_at
FROM bgproperties_locations;
ALTER TABLE bgproperties_baseline ADD PRIMARY KEY (url);

CREATE VIEW rental_baselines AS
SELECT 'address'::text AS source,a.* FROM address_baseline a
UNION ALL
SELECT 'bgproperties',b.* FROM bgproperties_baseline b
WHERE b.offer_id IS NOT NULL AND b.url LIKE '%/AD'||b.offer_id||'BG_%';

CREATE VIEW rental_history AS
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
    WHERE b.source IN ('address','bgproperties')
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
