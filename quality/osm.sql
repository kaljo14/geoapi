-- Only operates on the disposable restore. Restrict joins to current dataset.
CREATE TEMP TABLE objects ON COMMIT DROP AS
 SELECT kind,id,name,house,ST_GeomFromText(shape,4326) AS geom FROM map_objects;
CREATE INDEX ON objects USING gist(geom);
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
SELECT json_build_array('osm_probe',kind,name,house,location_street(name||' №'||house),
       location_street('ул. '||name||' №'||house),anchors)
FROM paired ORDER BY kind,id;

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
