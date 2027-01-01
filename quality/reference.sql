-- Private offline benchmark only. No demographics, owners or coordinates.
-- Address matching sees names and numbers only. Containment is evaluated
-- independently, never passed to candidate generation.
BEGIN TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY;
SELECT json_build_array('dataset',dataset_id) FROM cadastre_current;
SELECT json_build_array('building',b.building_id,b.address,location_street(b.address),
    b.purpose IN ('Гараж','Постройка на допълващото застрояване','Сграда за енергопроизводство'))
FROM cadastre_buildings b JOIN cadastre_current c USING(dataset_id)
ORDER BY b.building_id COLLATE "C";
WITH addresses AS (
 SELECT id, properties->>'nstreetnam' AS road, properties->>'nnumber' AS house,
        properties->>'nsubnumber' AS suffix, geom
 FROM sofiaplan_census_addresses
 WHERE properties->>'ecode_settlem'='68134' AND properties->>'nstreetnam' ~ '^(УЛ|БУЛ|ПЛ)[.]'
)
SELECT json_build_array('probe',s.road,s.house,s.suffix,location_street(s.road||' №'||s.house),
  CASE WHEN ST_NPoints(s.geom)=1 THEN ARRAY(
    SELECT b.building_id FROM cadastre_buildings b JOIN cadastre_current c USING(dataset_id)
    WHERE ST_Covers(b.geom,s.geom) ORDER BY b.building_id LIMIT 2
  ) END)
FROM addresses s ORDER BY s.id;
-- A second, commercial-only benchmark with a recorded parent. Do not give
-- the matcher an entrance, level, unit ID, name or number. Shared registry
-- origin makes this a consistency test, not independent spatial truth.
WITH commercial_uses(purpose,sector) AS (VALUES
 ('За търговска дейност','retail'), ('За офис','office'),
 ('За склад','storage'), ('За обществено хранене','food'),
 ('За здравни и социални услуги','health_social'),
 ('За обслужваща дейност за битови услуги','personal_services'),
 ('За спортна и развлекателна дейност','sport_leisure'),
 ('За делова и административна дейност','administrative'),
 ('За детско заведение','childcare')
), commercial_units AS (
 SELECT u.building_id,p.sector AS kind,
   (regexp_match(u.address, '(?:^|, *)((?:ул|бул|пл)[.]? *[^,№]+?) *№ *([^,№]+)(?:,|$)','i')) AS parts
 FROM cadastre_units u JOIN cadastre_current c USING(dataset_id)
 JOIN commercial_uses p ON p.purpose=u.purpose
)
SELECT json_build_array('unit',kind,parts[1],parts[2],
   location_street(parts[1]||' №'||parts[2]),building_id)
FROM commercial_units ORDER BY building_id COLLATE "C",kind,parts;
-- Separate evidence, deduplicated to buildings, no commercial units.
WITH supporting AS (
 SELECT DISTINCT u.building_id,
   (regexp_match(u.address, '(?:^|, *)((?:ул|бул|пл)[.]? *[^,№]+?) *№ *([^,№]+)(?:,|$)','i')) AS parts
 FROM cadastre_units u JOIN cadastre_current c USING(dataset_id)
 WHERE u.kind='apartment' AND u.purpose IS DISTINCT FROM 'За офис' AND u.address LIKE '%№%'
)
SELECT json_build_array('support',building_id,parts[1],parts[2])
FROM supporting WHERE parts IS NOT NULL ORDER BY building_id COLLATE "C",parts;
-- Two disjoint non-target uses. A garage can have a different building
-- ID from the unit at the same address. It only contributes to a veto.
WITH additional AS (
 SELECT DISTINCT u.building_id,CASE WHEN u.purpose='Гараж' THEN 'garage' ELSE 'studio' END AS role,
   (regexp_match(u.address, '(?:^|, *)((?:ул|бул|пл)[.]? *[^,№]+?) *№ *([^,№]+)(?:,|$)','i')) AS parts
 FROM cadastre_units u JOIN cadastre_current c USING(dataset_id)
 WHERE u.kind='other' AND (u.purpose='Гараж' OR u.purpose LIKE 'Ателие в жилищна%') AND u.address LIKE '%№%'
)
SELECT json_build_array('additional',role,building_id,parts[1],parts[2])
FROM additional WHERE parts IS NOT NULL ORDER BY role,building_id COLLATE "C",parts;
COMMIT;
