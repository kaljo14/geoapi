-- Private JSONL on stdout. Use psql -XqAt -v ON_ERROR_STOP=1. No photos,
-- descriptions or contacts. The old snapshot predates migration 61.
BEGIN TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL TIME ZONE 'UTC';
\if :{?clue}
\else
\echo 'Pass -v clue="$(cat internal/handler/market_street_clue.sql)" to use the real API expression.'
\quit 1
\endif
SELECT to_regclass('located_offers') IS NOT NULL AS have_review \gset
\if :have_review
\set inventory located_offers
\else
\set inventory offers
\endif
WITH ranked AS (
  SELECT o.source, o.external_id, o.current_observation, o.missing_count, o.first_seen,
    o.last_seen, o.property_group, o.location IS NOT NULL AS pin,
    ST_X(o.location) AS lng, ST_Y(o.location) AS lat,
    b.fields, b.quality, b.geo_source, b.canonical_url, b.observed_at,
    CASE WHEN o.source LIKE '%\_sale' THEN 'sale' ELSE 'rent' END AS market,
    CASE b.fields->>'property_type'
      WHEN 'Магазин' THEN 'Shop' WHEN 'Офис' THEN 'Office' WHEN 'Offices' THEN 'Office'
      WHEN 'Цех/Склад' THEN 'Workshop / warehouse'
      WHEN 'Офис Сграда/Търговски център' THEN 'Commercial building'
      ELSE b.fields->>'property_type' END AS kind,
    o.property_group IS NULL OR row_number() OVER (
      PARTITION BY (o.source LIKE '%\_sale'),o.property_group ORDER BY
      o.missing_count, o.location IS NULL, b.fields->>'price_eur' IS NULL, o.source,o.external_id
    )=1 AS winner
  FROM :inventory o JOIN offer_observations b ON b.id=o.current_observation
  WHERE o.lifecycle='active' AND o.source IN ('imot','imoti','address','bgproperties','home2u',
    'imot_sale','imoti_sale','address_sale','bgproperties_sale','home2u_sale')
), commercial AS (
  -- Exact Business filter from src/composables/commercialListings.ts.
  SELECT * FROM ranked WHERE winner AND kind IN (
    'Shop','Office','Заведение','Склад','Търговско помещение','Commercial building',
    'Търговски комплекс','Bar & Restaurant','Workshop / warehouse','Пром. помещение',
    'Фабрика/завод','Автомивка','Автосервиз','Бензиностанция/газстанция','Аптека','Клиника',
    'Лекарски кабинет','Стоматологичен кабинет','Банков офис','Детски център',
    'Дом за възрастни хора','Фитнес зала','Фризьорски/козметичен салон','Спа/соларно студио',
    'Фотографско студио','Хотел','Ферма','Соларен парк')
)
SELECT json_build_object(
 'source',c.source,'id',c.external_id,'obs_id',c.current_observation,'market',c.market,
 'first_seen',c.first_seen,'last_seen',c.last_seen,'observed_at',c.observed_at,
 'missing',c.missing_count,'grouped',c.property_group IS NOT NULL,
 'url',c.canonical_url,'kind',c.kind,'raw_kind',c.fields->>'property_type',
 'district',c.fields->>'neighborhood','area',c.fields->>'area_sqm','max_area',c.fields->>'area_max_sqm',
 'price',c.fields->>'price_eur','currency',c.fields->>'currency','period',c.fields->>'period',
 'price_from',coalesce((c.fields->>'price_from')::boolean,false),'transaction',c.fields->>'transaction',
 'floor',c.fields->'floor','vat',c.fields->>'vat','pin',c.pin,'geo_source',c.geo_source,
 'lng',c.lng,'lat',c.lat,'quality',c.quality,'has_address',nullif(c.fields->>'address_text','') IS NOT NULL,
 'reposts',jsonb_array_length(c.fields->'reposts'),
\if :have_review
 'location_category',CASE WHEN e.observation_id=c.current_observation THEN e.evidence->>'category'
                          WHEN e.observation_id IS NOT NULL THEN 'stale' END,
 'location_rule',CASE WHEN e.observation_id=c.current_observation THEN e.evidence->>'rule' END,
 -- Only a road for the independent review check. Never expose a building
 -- identifier or a house number in this export.
 'registry_road',CASE WHEN e.observation_id=c.current_observation AND e.evidence->>'category'='building'
   THEN (SELECT location_street(split_part(b.address,'№',1))
     FROM cadastre_current active JOIN cadastre_buildings b USING(dataset_id)
     WHERE b.building_id=e.evidence->>'building' AND b.address ~ '^[^№]+№ *[0-9]+[а-яА-Яa-zA-Z]? *$'
       AND b.address !~* '(^|,\s*)(ул|улица|бул|булевард|пл|площад)([.]|\s)[^№]*,') END,
\else
 'location_category',NULL,'location_rule',NULL,
\endif
 'clue',:clue,
 'last_run',r.status,'last_run_at',r.started_at)
FROM commercial c
CROSS JOIN LATERAL (
  SELECT c.source,c.external_id,c.canonical_url AS url,c.kind AS category,c.missing_count,
         'active' AS lifecycle,CASE WHEN c.pin THEN 1 END AS location,trim(c.fields->>'neighborhood') AS neighborhood
) p
\if :have_review
LEFT JOIN listing_location_evidence e ON (c.source,c.external_id)=(e.source,e.external_id)
\endif
LEFT JOIN (SELECT DISTINCT ON (source) source,status,started_at
           FROM ingestion_runs WHERE mode='collect' ORDER BY source,started_at DESC,id DESC) r
  ON r.source=c.source
ORDER BY c.source COLLATE "C",c.external_id COLLATE "C";
COMMIT;
