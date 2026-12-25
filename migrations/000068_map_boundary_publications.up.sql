CREATE TABLE map_boundary_publications (
    revision text PRIMARY KEY,
    features jsonb NOT NULL,
    checked_at timestamptz NOT NULL
);
-- Keep the existing deployment for rollback before the first reviewed update.
INSERT INTO map_boundary_publications
SELECT 'before-68',jsonb_build_object('type','FeatureCollection','features',jsonb_agg(
    jsonb_build_object('type','Feature','properties',properties,'geometry',ST_AsGeoJSON(geom,12)::jsonb)
)),now() FROM sofiaplan_neighborhoods HAVING count(*)>0;
