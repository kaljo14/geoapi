-- Private scan membership for exact historical replays. Pair with health.sql
-- to exclude every incomplete manifest, including old 'complete' statuses.
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL TIME ZONE 'UTC';
SET LOCAL statement_timeout='240s';
SET LOCAL work_mem='64MB';
WITH scans AS MATERIALIZED (
 SELECT i.id,i.source,i.observed_at FROM ingestion_runs i
 WHERE i.source IN ('imot','imot_sale') AND i.status='complete' AND i.mode='collect'
), members AS (
 SELECT s.id,s.observed_at,b.id AS obs FROM scans s JOIN offer_observations b ON b.run_id=s.id
 UNION ALL
 SELECT s.id,s.observed_at,t.obs FROM scans s JOIN scan_reused_observations x ON x.run_id=s.id
 CROSS JOIN LATERAL unnest(x.observation_ids) AS t(obs)
), ads AS MATERIALIZED (
 SELECT b.id,b.source,b.external_id,b.canonical_url,b.fields->>'neighborhood' AS district,
   CASE b.fields->>'property_type' WHEN 'Магазин' THEN 'Shop' WHEN 'Офис' THEN 'Office'
     ELSE b.fields->>'property_type' END AS kind,
   b.fields->>'area_sqm' AS area,b.fields->>'price_eur' AS price,
   b.fields->'floor' AS floor,b.fields->>'vat' AS vat
 FROM offer_observations b
 WHERE b.source IN ('imot','imot_sale') AND b.fields->>'property_type' IN (
 'Магазин','Shop','Офис','Office','Заведение','Склад','Търговско помещение','Commercial building',
 'Търговски комплекс','Bar & Restaurant','Workshop / warehouse','Пром. помещение','Фабрика/завод',
 'Автомивка','Автосервиз','Бензиностанция/газстанция','Аптека','Клиника','Лекарски кабинет',
 'Стоматологичен кабинет','Банков офис','Детски център','Дом за възрастни хора','Фитнес зала',
 'Фризьорски/козметичен салон','Спа/соларно студио','Фотографско студио','Хотел','Ферма','Соларен парк')
), periods AS (
 SELECT obs,array_agg(observed_at ORDER BY observed_at) AS present FROM members GROUP BY obs
)
SELECT json_build_array(a.source,a.external_id,a.id,a.kind,a.area,a.price,a.floor,a.vat,
    :clue,periods.present)
FROM ads a JOIN periods ON periods.obs=a.id
CROSS JOIN LATERAL (
 SELECT a.source,a.external_id,a.canonical_url AS url,a.kind AS category,0 AS missing_count,
  'active' AS lifecycle,NULL::text AS location,trim(a.district) AS neighborhood
) p ORDER BY a.source,a.id;
COMMIT;
