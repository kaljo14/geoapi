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
SELECT current_database(), version, (SELECT count(*) FROM ingestion_runs) runs,
    (SELECT count(artifact_ref) FROM ingestion_runs) archives FROM schema_migrations;

-- Inline owner scope as a list of raw portal names. DISTINCT ON supplies an
-- independent rendering of the API's winner definition, before filtering.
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
, samples AS (
 SELECT market AS scope,* FROM commercial
 UNION ALL SELECT 'shop',* FROM commercial WHERE market='rent' AND shop
 UNION ALL SELECT 'pilot',* FROM commercial WHERE pilot
 UNION ALL SELECT 'small',* FROM commercial WHERE small
 UNION ALL SELECT 'pilot_core',* FROM commercial WHERE pilot AND lower(district) IN ('център','лозенец','center','tsentar','centre','lozenets')
)
SELECT scope,count(*) AS listings, count(*) FILTER (WHERE pin) AS saved, count(level) AS floors,
       count(*) FILTER (WHERE level=0) AS ground, count(*) FILTER (WHERE NOT terms) AS unknown_vat,
       count(*) FILTER (WHERE pin AND level IS NOT NULL AND terms) AS all_three,
       count(*) FILTER (WHERE missing_count>0) AS missed, count(address_text) AS address_count,
       count(*) FILTER (WHERE property_group IS NOT NULL) AS grouped,
       max(last_seen) AS last_seen, count(DISTINCT (source,external_id)) AS distinct_listings
FROM samples GROUP BY scope ORDER BY scope;

:base
SELECT source, count(*) AS ads,count(*) FILTER (WHERE pilot) AS pilot,
       count(*) FILTER (WHERE pilot AND pin) AS pilot_pins,
       count(level) FILTER (WHERE pilot) AS pilot_floors,
       count(*) FILTER (WHERE pilot AND NOT terms) AS pilot_unknown_vat,
       count(price) AS priced,count(area) AS sized,count(level) AS floor,
       count(*) FILTER (WHERE terms) AS terms,count(*) FILTER (WHERE pin) AS pins,
       count(*) FILTER (WHERE pin AND quality='approximate') AS approx,
       count(*) FILTER (WHERE missing_count>0) AS missed,
       count(*) FILTER (WHERE currency<>'EUR' OR trans<>market OR period<>CASE WHEN market='rent' THEN 'month' ELSE 'total' END) AS foreign_terms,
       count(reposts) AS with_reposts
FROM commercial GROUP BY source ORDER BY source;

:base
, links AS (
 SELECT *, split_part(canonical_url,'-grad-sofiya-',2) AS tail FROM commercial
 WHERE source IN ('imot','imot_sale') AND missing_count=0 AND NOT pin
), hints AS (
 SELECT *, tail ~ '-(ul|pl|bul)-' clue,
    tail ~ '^[a-z0-9]+(-[a-z0-9]+)*-(ul|pl|bul)-[a-z]+(-[a-z]+)*$'
    AND tail !~ '-(bl|do|nomer|sreshtu)-'
    AND tail !~ '-(ul|pl|bul)-.*-(ul|pl|bul)-' AS named
 FROM links
)
SELECT market,count(*) AS eligible, count(*) FILTER (WHERE clue) AS marker,
       count(*) FILTER (WHERE named) AS simple_name,
       count(*) FILTER (WHERE named AND shop) AS simple_shop,
       count(*) FILTER (WHERE named AND pilot) AS simple_pilot,
       count(*) FILTER (WHERE clue AND NOT named) AS complex,
       count(*) FILTER (WHERE clue AND tail ~ '-(ul|pl|bul)-.*[0-9]') AS digit_clues,
       count(*) FILTER (WHERE tail ~ '-bl-') AS blocks
FROM hints GROUP BY market ORDER BY market;

:base
SELECT i.source,count(*) FILTER (WHERE i.status='complete') AS complete,
       count(*) FILTER (WHERE i.status='failed') AS failed, (array_agg(i.status ORDER BY i.started_at DESC))[1] AS latest,
       max(i.observed_at) FILTER (WHERE i.status='complete') AS last_good
FROM ingestion_runs i WHERE i.mode='collect' AND i.source IN (SELECT source FROM commercial)
GROUP BY i.source ORDER BY i.source;

\if :post61
:base
SELECT c.market,coalesce(e.evidence->>'category','none') AS evidence, count(*) AS total,
 count(*) FILTER (WHERE c.current_observation=e.observation_id) AS current_count,
 count(*) FILTER (WHERE c.current_observation=e.observation_id AND c.missing_count=0) AS fresh,
 count(*) FILTER (WHERE c.current_observation<>e.observation_id) AS stale,
 count(*) FILTER (WHERE c.current_observation<>e.observation_id AND b.content_hash=p.content_hash AND b.canonical_url=p.canonical_url) AS same_business,
 count(*) FILTER (WHERE c.current_observation=e.observation_id AND c.missing_count=0 AND c.pilot) AS pilot_fresh
FROM commercial c LEFT JOIN listing_location_evidence e USING(source,external_id)
JOIN offer_observations p ON p.id=c.current_observation
LEFT JOIN offer_observations b ON b.id=e.observation_id
WHERE c.source IN ('imot','imot_sale') GROUP BY 1,2 ORDER BY 1,2;

:base
SELECT c.market,v.validation,v.rule,count(*) AS proposed,
       count(*) FILTER (WHERE v.hits=1) AS one_hit,count(*) FILTER (WHERE v.donors=1) AS one_donor
FROM commercial c JOIN listing_location_candidates v USING(source,external_id)
GROUP BY 1,2,3 ORDER BY 1,2,3;
SELECT (SELECT count(*) FROM listing_location_reviews) AS reviews,
       (SELECT count(*) FROM listing_location_releases) AS releases;
\endif

:base
, translated AS (
  SELECT *, CASE lower(trim(district))
    WHEN 'center' THEN 'център' WHEN 'druzhba 1' THEN 'дружба 1'
    WHEN 'gorna banya' THEN 'горна баня' WHEN 'ivan vazov' THEN 'иван вазов'
    WHEN 'levski v' THEN 'левски в' WHEN 'lozenets' THEN 'лозенец'
    WHEN 'lyulin 8' THEN 'люлин 8' WHEN 'lyulin - tsentar' THEN 'люлин - център'
    WHEN 'mladost 1' THEN 'младост 1' WHEN 'ovcha kupel 1' THEN 'овча купел 1'
    WHEN 'vitosha' THEN 'витоша' WHEN 'banishora' THEN 'банишора'
    WHEN 'dragalevtsi' THEN 'драгалевци' WHEN 'geo milev' THEN 'гео милев'
    WHEN 'industrial zone slatina' THEN 'спз слатина' WHEN 'knyazhevo' THEN 'княжево'
    WHEN 'levski g' THEN 'левски г' WHEN 'malinova dolina' THEN 'малинова долина'
    WHEN 'oborishte' THEN 'оборище' WHEN 'lyulin 2' THEN 'люлин 2'
    WHEN 'бели брези' THEN 'белите брези' ELSE lower(trim(district)) END AS dist
  FROM commercial WHERE missing_count=0 AND market='rent' AND trans='rent' AND period='month'
    AND currency='EUR' AND NOT price_from AND price>0 AND area>0 AND ceiling IS NULL
    AND property_group IS NULL AND trim(district)<>''
), sized AS (
  SELECT *,count(*) OVER (PARTITION BY dist,kind,area,price) AS cluster
  FROM translated
), linked AS (
  SELECT a.kind, a.pilot OR b.pilot AS pilot, a.source src1,b.source src2,
      a.area=b.area AS exact_area,a.price=b.price AS exact_price,
      a.vat=b.vat AS same_vat,a.terms AND b.terms AND a.vat=b.vat AS vat_agrees,
      a.terms AND b.terms AND a.vat<>b.vat AS vat_conflict,
      a.level<>b.level AS floor_conflict,a.level=b.level AS floor_agrees,
      a.cluster=b.cluster AND a.cluster=2 AS isolated, a.pin OR b.pin AS any_pin,
      CASE WHEN a.pin AND b.pin THEN ST_DistanceSphere(p.location,q.location) END AS distance
  FROM sized a JOIN sized b ON a.source<b.source AND a.kind=b.kind AND a.dist=b.dist
      AND abs(a.price-b.price)<=0.05*greatest(a.price,b.price)
      AND abs(a.area-b.area)<=0.05*greatest(a.area,b.area)
  JOIN offers p ON (p.source,p.external_id)=(a.source,a.external_id)
  JOIN offers q ON (q.source,q.external_id)=(b.source,b.external_id)
)
SELECT kind, count(*) AS near_pairs, count(*) FILTER (WHERE exact_area AND exact_price) AS same_terms,
    count(*) FILTER (WHERE exact_area AND exact_price AND isolated) AS isolated,
    count(*) FILTER (WHERE exact_area AND exact_price AND isolated AND same_vat AND floor_conflict IS NOT TRUE AND (distance IS NULL OR distance<=100)) AS matches,
    count(*) FILTER (WHERE exact_area AND exact_price AND isolated AND same_vat AND floor_conflict IS NOT TRUE AND (distance IS NULL OR distance<=100) AND pilot) AS pilot,
    count(*) FILTER (WHERE exact_area AND exact_price AND floor_agrees) AS same_floor,
    count(*) FILTER (WHERE exact_area AND exact_price AND vat_agrees) AS known_same_vat,
    count(*) FILTER (WHERE exact_area AND exact_price AND any_pin) AS with_pin,
    count(*) FILTER (WHERE floor_conflict OR vat_conflict OR distance>100) AS near_conflicts,
    count(*) FILTER (WHERE (floor_conflict OR vat_conflict OR distance>100) AND exact_area AND exact_price) AS exact_conflicts
FROM linked GROUP BY kind ORDER BY kind;

SELECT current_database()='quality' AS actual \gset
\if :actual
:base
, distances AS (
 SELECT c.source,c.external_id,c.pilot,c.shop, o.location, d.nearby,d.covers,d.with_retail,
    d.compatible, d.any_commercial
 FROM commercial c JOIN offers o USING(source,external_id)
 CROSS JOIN LATERAL (
    SELECT count(*) AS nearby, count(*) FILTER (WHERE ST_Covers(b.geom,o.location)) AS covers,
           count(*) FILTER (WHERE b.purpose ILIKE '%търгов%') AS any_commercial,
           count(*) FILTER (WHERE EXISTS(SELECT FROM cadastre_units u
                WHERE (u.dataset_id,u.building_id)=(b.dataset_id,b.building_id) AND u.kind='retail')) AS with_retail,
           count(*) FILTER (WHERE EXISTS(SELECT FROM cadastre_units u
                WHERE (u.dataset_id,u.building_id)=(b.dataset_id,b.building_id) AND u.kind='retail'
                      AND abs(u.area-c.area)<=greatest(1.0,0.05*c.area))) AS compatible
    FROM cadastre_buildings b JOIN cadastre_current x USING(dataset_id)
    WHERE b.geom && ST_Expand(o.location,0.001)
      AND ST_DWithin(b.geom::geography,o.location::geography,25)
 ) d
 WHERE c.pin AND o.location IS NOT NULL
), sub AS (
 SELECT 'all' AS scope,* FROM distances
 UNION ALL SELECT 'shop',* FROM distances WHERE shop
 UNION ALL SELECT 'pilot',* FROM distances WHERE pilot
)
SELECT scope,count(*) AS pins,count(DISTINCT ST_AsEWKB(location)) AS unique_positions,
   count(*) FILTER (WHERE nearby=0) none_25m,count(*) FILTER (WHERE nearby=1) one_25m,
   count(*) FILTER (WHERE nearby>1) many_25m, count(*) FILTER (WHERE covers=1) inside_one,
   count(*) FILTER (WHERE covers>1) inside_many,count(*) FILTER (WHERE covers=1 AND nearby>1) inside_one_near_many,
   count(*) FILTER (WHERE with_retail=1) one_with_retail,count(*) FILTER (WHERE compatible=1) one_compatible,
   count(*) FILTER (WHERE any_commercial>0) any_commercial
FROM sub GROUP BY scope ORDER BY scope;

:base
, record AS (
 SELECT c.source,c.external_id,c.level,c.price,c.vat,c.district,c.area,c.pilot,c.prop,
    count(DISTINCT h.fields->>'floor') AS previous_floors,
    count(DISTINCT nullif(h.fields->>'vat','unknown')) AS previous_vat,
    count(DISTINCT (h.fields->>'lat',h.fields->>'lng')) FILTER (WHERE h.fields->>'lat' IS NOT NULL) AS previous_pins
 FROM commercial c JOIN offer_observations h ON (c.source,c.external_id)=(h.source,h.external_id)
 WHERE h.observed_at<=c.last_seen AND h.canonical_url=c.canonical_url
    AND (h.fields->>'property_type',h.fields->>'neighborhood',nullif(h.fields->>'area_sqm','')::numeric)=(c.prop,c.district,c.area)
    AND (h.fields->>'price_eur')::numeric IS NOT DISTINCT FROM c.price
 GROUP BY 1,2,3,4,5,6,7,8,9
)
SELECT source, count(*) as current, count(*) FILTER (WHERE level IS NULL AND previous_floors=1) AS prior_floor,
 count(*) FILTER (WHERE level IS NULL AND previous_floors=1 AND pilot) AS pilot_floor,
 count(*) FILTER (WHERE vat='unknown' AND previous_vat=1) AS prior_terms,
 count(*) FILTER (WHERE previous_pins>1) AS moved, count(*) FILTER (WHERE previous_floors>1) AS contradictory_floors,
 count(*) FILTER (WHERE previous_vat>1) AS contradictory_vat
FROM record GROUP BY source ORDER BY source;

:base
SELECT c.market,c.kind, count(*) AS n, count(*) FILTER (WHERE c.level=0) AS ground,
       count(*) FILTER (WHERE c.level<0) AS basement,
       count(*) FILTER (WHERE c.level IS NOT NULL) AS supplied
FROM commercial c WHERE c.source IN ('imot','imot_sale') AND c.kind IN ('Shop','Office','Склад','Заведение')
GROUP BY 1,2 ORDER BY 1,2;
SELECT count(*) AS observation_rows,
       count(*) FILTER (WHERE fields ? 'address_text') with_address,
       count(*) FILTER (WHERE fields ? 'description') with_description
FROM offer_observations;
\endif
COMMIT;
