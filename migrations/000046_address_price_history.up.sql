-- Freeze the legacy snapshot without advancing the live cursor or triggering alerts.
CREATE TABLE address_baseline AS
SELECT offer_id, url, property_type, neighborhood, area_sqm, price_eur, floor, scraped_at
FROM adres_locations;
ALTER TABLE address_baseline ADD PRIMARY KEY (offer_id);

-- Keep the first known terms and each subsequent change. The full half-hourly
-- observations remain available separately without an ever-growing UI payload.
CREATE VIEW address_rent_history AS
WITH relevant AS (
    SELECT DISTINCT observation_id FROM offer_events
    WHERE transition IN ('new','price_changed','terms_changed','relisted')
), samples AS (
    SELECT offer_id, scraped_at AS observed_at, price_eur, area_sqm, true AS baseline
    FROM address_baseline WHERE scraped_at IS NOT NULL
    UNION ALL
    SELECT b.external_id::bigint, b.observed_at, (b.fields->>'price_eur')::numeric,
           (b.fields->>'area_sqm')::numeric, false
    FROM relevant r JOIN offer_observations b ON b.id=r.observation_id
    WHERE b.source='address'
), ordered AS (
    SELECT *, lag(price_eur) OVER w AS prior_price, lag(area_sqm) OVER w AS prior_area,
           lag(baseline) OVER w AS prior_baseline
    FROM samples WINDOW w AS (PARTITION BY offer_id ORDER BY observed_at, baseline DESC)
)
SELECT offer_id, observed_at, price_eur, area_sqm,
       round(price_eur / nullif(area_sqm,0), 2) AS price_per_sqm, baseline
FROM ordered
WHERE prior_baseline IS NULL OR prior_baseline OR
      price_eur IS DISTINCT FROM prior_price OR area_sqm IS DISTINCT FROM prior_area;
