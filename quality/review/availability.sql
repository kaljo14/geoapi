-- Private independent review. psql -X -v ON_ERROR_STOP=1. Only aggregate outputs.
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL TIME ZONE 'UTC';
SELECT to_regclass('listing_location_evidence') IS NOT NULL AS post61,
       to_regclass('located_offers') IS NOT NULL AS located \gset
\if :located
\set inventory located_offers
\else
\set inventory offers
\endif
SELECT $base$
WITH raw AS (
    SELECT o.source, o.external_id, o.current_observation,
           o.location IS NOT NULL AS pin, o.missing_count, o.property_group,
           o.last_seen, b.observed_at, b.canonical_url, b.quality,
           b.fields->>'property_type' AS prop, b.fields->>'neighborhood' AS district,
           nullif(b.fields->>'area_sqm','')::numeric AS area,
           nullif(b.fields->>'area_max_sqm','')::numeric AS ceiling,
           nullif(b.fields->>'price_eur','')::numeric AS price,
           coalesce((b.fields->>'price_from')::boolean,false) AS price_from,
           (b.fields->>'floor')::integer AS level,
           coalesce(b.fields->>'vat' IN ('included','excluded'),false) AS terms,
           b.fields->>'vat' AS vat, b.fields->>'address_text' AS address_text,
           b.fields->>'currency' AS currency, b.fields->>'period' AS period,
           b.fields->>'transaction' AS trans, b.fields->'reposts' AS reposts,
           CASE WHEN right(o.source,5)='_sale' THEN 'sale' ELSE 'rent' END AS market
    FROM _INVENTORY_ o JOIN offer_observations b ON b.id=o.current_observation
    WHERE o.lifecycle='active' AND o.source IN ('address','imot','imoti','home2u','bgproperties',
        'address_sale','imot_sale','imoti_sale','home2u_sale','bgproperties_sale')
), selected AS (
    SELECT * FROM raw WHERE property_group IS NULL
    UNION ALL
    (SELECT DISTINCT ON (market,property_group) * FROM raw WHERE property_group IS NOT NULL
       ORDER BY market,property_group,missing_count,pin DESC,price IS NULL,source,external_id)
), commercial AS (
    SELECT *, prop IN ('Магазин','Shop') shop,
           market='rent' AND prop IN ('Магазин','Shop') AND area<=150
             AND coalesce(ceiling,area)>=50 AND price<=2000 AS pilot,
           market='rent' AND prop IN ('Магазин','Shop') AND area<=60
             AND coalesce(ceiling,area)>=30 AND price<=1900 AS small,
           CASE WHEN prop IN ('Магазин','Shop') THEN 'Shop'
                WHEN prop IN ('Офис','Office','Offices') THEN 'Office'
                WHEN prop='Цех/Склад' THEN 'Workshop / warehouse'
                WHEN prop='Офис Сграда/Търговски център' THEN 'Commercial building'
                ELSE prop END AS kind
    FROM selected WHERE prop IN (
       'Shop','Магазин','Office','Офис','Offices','Заведение','Склад','Търговско помещение',
       'Commercial building','Офис Сграда/Търговски център','Търговски комплекс','Bar & Restaurant',
       'Workshop / warehouse','Цех/Склад','Пром. помещение','Фабрика/завод','Автомивка','Автосервиз',
       'Бензиностанция/газстанция','Аптека','Клиника','Лекарски кабинет','Стоматологичен кабинет',
       'Банков офис','Детски център','Дом за възрастни хора','Фитнес зала',
       'Фризьорски/козметичен салон','Спа/соларно студио','Фотографско студио','Хотел','Ферма','Соларен парк')
)
$base$ AS source_query \gset
SELECT replace(:'source_query','_INVENTORY_',:'inventory') AS base \gset

:base
, sample_time AS (
  SELECT max(checked_at) AS time FROM offer_galleries WHERE source IN ('imot','imot_sale','imot_oblast_sale')
), seen AS (
  SELECT c.market,c.pilot, c.missing_count,c.current_observation=e.observation_id AS bound,
      e.checked_at >= f.time-interval '7 days' AND c.last_seen>=f.time-interval '7 days'
         AND e.checked_at<=f.time AND c.last_seen<=f.time AS fresh,
      c.missing_count=0 AND c.pin=false AND c.trans=c.market
       AND c.period=CASE WHEN c.market='rent' THEN 'month' ELSE 'total' END
       AND c.price>0 AND c.area>0 AND c.currency='EUR' AND NOT c.price_from AND c.ceiling IS NULL AS eligible,
      coalesce(e.evidence->>'category','none') AS state,
      g.retry_at IS NULL OR g.retry_at<=f.time OR o.last_changed>g.checked_at AS due,
      g.retry_at <= f.time+interval '24 hours' AS soon,
      g.retry_at <= f.time+interval '72 hours' AS due_in_three_days,
      b.content_hash=p.content_hash AND b.canonical_url=p.canonical_url AS same_core
  FROM commercial c JOIN offers o USING(source,external_id) CROSS JOIN sample_time f
   LEFT JOIN listing_location_evidence e USING(source,external_id)
   LEFT JOIN offer_galleries g USING(source,external_id)
   LEFT JOIN offer_observations b ON b.id=e.observation_id
   JOIN offer_observations p ON p.id=o.current_observation
  WHERE c.source IN ('imot','imot_sale')
), cohorts AS (
  SELECT market AS scope,* FROM seen UNION ALL SELECT 'pilot',* FROM seen WHERE pilot
)
SELECT scope,count(*) AS total,
 count(*) FILTER(WHERE eligible) AS can_bind,
 count(*) FILTER(WHERE eligible AND bound AND fresh AND state NOT IN ('unavailable','none')) AS possible,
 count(*) FILTER(WHERE eligible AND NOT bound AND same_core) AS stale,
 count(*) FILTER(WHERE eligible AND NOT bound AND same_core AND NOT due) AS stale_no_refresh,
 count(*) FILTER(WHERE eligible AND due) AS due,
 count(*) FILTER(WHERE eligible AND (due OR soon)) AS due_24h,
 count(*) FILTER(WHERE eligible AND (due OR due_in_three_days)) AS due_72h
FROM cohorts GROUP BY scope ORDER BY scope;
COMMIT;
