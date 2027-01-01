-- Only operates on the disposable restore. Restrict joins to current dataset.
CREATE TEMP TABLE objects ON COMMIT DROP AS
 SELECT kind,id,name,house,ST_GeomFromText(shape,4326) AS geom FROM map_objects;
CREATE INDEX ON objects USING gist(geom);
CREATE INDEX ON objects USING gist(geom) WHERE kind='road';
ANALYZE objects;
SELECT json_build_array('osm_count',kind,count(*),count(*) FILTER(WHERE ST_IsValid(geom)))
FROM objects GROUP BY kind ORDER BY kind;

-- Inputs to the matcher are deliberately blind to position. For a building
-- require >=80% overlap in both directions. An unlinked or multi-hit object is
-- not labelled. A point only tests strict containment. OSM is not ground truth.
WITH bounded AS MATERIALIZED (
 SELECT kind,id,name,house,geom FROM objects
 WHERE kind IN ('building','node') AND ST_IsValid(geom)
), paired AS (
 SELECT s.*,ARRAY(
   SELECT b.building_id
   FROM cadastre_buildings b JOIN cadastre_current c USING(dataset_id)
   WHERE b.geom && s.geom AND
     CASE WHEN s.kind='node' THEN ST_Contains(b.geom,s.geom)
          ELSE ST_Area(ST_Intersection(s.geom,b.geom)) >=
               0.8*greatest(ST_Area(b.geom),ST_Area(s.geom)) END
   ORDER BY b.building_id LIMIT 2
 ) AS anchors FROM bounded s
)
-- Test recovering an omitted street type against *explicitly typed* local
-- road names. No nearest-neighbour selection or house number interpolation.
SELECT json_build_array('osm_probe',p.kind,p.name,p.house,location_street(p.name||' №'||p.house),
       location_street('ул. '||p.name||' №'||p.house),p.anchors,CASE WHEN p.kind='building' THEN ARRAY(
         SELECT DISTINCT r.name COLLATE "C" FROM objects r
         WHERE r.kind='road' AND r.geom && ST_Expand(p.geom,0.001)
           AND ST_DWithin(r.geom::geography,p.geom::geography,50) ORDER BY 1
       ) END)
FROM paired p ORDER BY p.kind,p.id;

-- This is a street/district plausibility check, never a point proposal.
WITH segments AS (
 SELECT m.name AS road, location_district(n.properties->>'kvname') AS district
 FROM objects m LEFT JOIN sofiaplan_neighborhoods n ON ST_Intersects(m.geom,n.geom)
 WHERE m.kind='road'
)
SELECT json_build_array('osm_road',road,array_agg(DISTINCT district ORDER BY district))
FROM segments GROUP BY road ORDER BY road COLLATE "C";
SELECT json_build_array('osm_boundary',location_district(properties->>'kvname'),count(*))
FROM sofiaplan_neighborhoods GROUP BY location_district(properties->>'kvname') ORDER BY location_district(properties->>'kvname');

SELECT json_build_array('osm_square',name,array_agg(DISTINCT district ORDER BY district))
FROM (
 SELECT m.name,location_district(n.properties->>'kvname') AS district
 FROM objects m LEFT JOIN sofiaplan_neighborhoods n ON ST_Intersects(m.geom,n.geom)
 WHERE m.kind='square'
) s GROUP BY name ORDER BY name COLLATE "C";

-- A disagreement right on a boundary means something different from a
-- missing road across the city. Distances concern a road and a whole
-- neighborhood. No ad locations are computed or returned.
WITH neighborhoods AS MATERIALIZED (
 SELECT location_district(properties->>'kvname') AS district, geom, ST_Transform(geom,32634) AS metres
 FROM sofiaplan_neighborhoods
), nearby AS (
 SELECT m.name,n.district,min(ST_Distance(ST_Transform(m.geom,32634),n.metres)) AS separation
 FROM neighborhoods n JOIN objects m ON m.geom && ST_Expand(n.geom,0.004)
 WHERE m.kind='road' GROUP BY m.name,n.district
)
SELECT json_build_array('osm_separation',name,district,
 CASE WHEN separation<=25 THEN 25 WHEN separation<=100 THEN 100 ELSE 250 END)
FROM nearby WHERE separation>0 AND separation<=250
ORDER BY name COLLATE "C",district COLLATE "C";

-- Full cadastral street names only. Count distinct numeric cores in
-- Python across casing and punctuation variants. No coordinates.
WITH parsed AS MATERIALIZED (
 SELECT b.geom,(regexp_match(b.address, '(?:^|, *)((?:ул|бул|пл)[.] +[^,№]+?) *№ *([1-9][0-9]{0,3})[а-я]? *$','i')) AS parts
 FROM cadastre_current c JOIN cadastre_buildings b USING(dataset_id)
 WHERE b.address LIKE 'гр. София,%№%'
   AND b.address !~* '\m(ул|улица|бул|булевард|пл|площад)([.]|\s)[^№]*,'
   AND b.purpose NOT IN
    ('Гараж','Постройка на допълващото застрояване','Сграда за енергопроизводство')
), labels AS (
 SELECT DISTINCT p.parts[1] AS road,p.parts[2] AS house,location_district(n.properties->>'kvname') AS district
 FROM parsed p LEFT JOIN sofiaplan_neighborhoods n ON ST_Covers(n.geom,p.geom)
 WHERE p.parts IS NOT NULL
)
SELECT json_build_array('cad_road',road,house,district)
FROM labels ORDER BY road COLLATE "C",house COLLATE "C",district COLLATE "C";

-- A near name match does not establish a portal's area definition. Compare
-- street compatibility only. No relation geometry leaves the transaction.
SELECT json_build_array('osm_alternative',a.name,coalesce(ST_IsValid(a.geom),false),
  CASE WHEN ST_IsValid(a.geom) THEN round(ST_Area(a.geom::geography)/1000000.0::float8*100)/100 END,
  CASE WHEN ST_IsValid(a.geom) THEN ARRAY(
    SELECT DISTINCT r.name COLLATE "C" FROM objects r
    WHERE r.kind='road' AND ST_Intersects(a.geom,r.geom) ORDER BY 1
  ) END)
FROM objects a WHERE a.kind='outline' ORDER BY a.name COLLATE "C",a.id;

-- A nearby entrance is a collision risk, not the advertised unit's door.
WITH sample AS (
 SELECT pilot,ST_Point(lng,lat,4326) AS pt FROM saved
), nearby AS (
 SELECT pilot,(SELECT count(*) FROM objects b WHERE kind='entrance'
   AND geom && ST_Expand(pt,0.001) AND ST_DWithin(geom::geography,pt::geography,25)) AS n
 FROM sample
)
SELECT json_build_array('osm_entrance',coalesce(pilot::text,'all'),count(*),
 count(*) FILTER(WHERE n=0),count(*) FILTER(WHERE n=1),count(*) FILTER(WHERE n>1))
FROM nearby GROUP BY GROUPING SETS ((pilot),()) ORDER BY pilot;
ROLLBACK;
