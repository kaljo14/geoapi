-- Blind identity challenge. No unit IDs, house numbers, entrances, names,
-- plans or coordinates leave the disposable DB. Group and fold by building.
BEGIN TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY;
WITH kinds(purpose,sector) AS (VALUES
 ('За търговска дейност','retail'), ('За офис','office'),
 ('За склад','storage'), ('За обществено хранене','food'),
 ('За здравни и социални услуги','health_social'),
 ('За обслужваща дейност за битови услуги','personal_services'),
 ('За спортна и развлекателна дейност','sport_leisure'),
 ('За делова и административна дейност','administrative'),
 ('За детско заведение','childcare')
), population AS (
 SELECT u.building_id,u.area,u.floor,k.sector,
        bool_or(k.sector IS NOT NULL) OVER (PARTITION BY u.building_id) AS target
 FROM cadastre_units u JOIN cadastre_current c USING(dataset_id)
 LEFT JOIN kinds k ON k.purpose=u.purpose
)
SELECT json_build_array(
 dense_rank() OVER (ORDER BY u.building_id COLLATE "C"),
 substr(md5('unit-check/'||u.building_id),1,1) IN ('0','1','2','3'),
 u.sector,u.area::text,u.floor
)
FROM population u WHERE u.target
ORDER BY u.building_id COLLATE "C",u.sector,u.area,u.floor;
COMMIT;
