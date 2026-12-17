-- Invalidate a review even if an offer is withdrawn and later reappears
-- with the same fields. Ordinary rent changes leave the generation alone.
ALTER TABLE offers ADD COLUMN match_generation bigint NOT NULL DEFAULT 0;
CREATE FUNCTION rental_evidence(f jsonb) RETURNS jsonb IMMUTABLE LANGUAGE sql AS $$
 SELECT f - ARRAY['price_eur','vat','price_from','scraped_at','currency','period']
$$;
CREATE FUNCTION rental_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.lifecycle IS DISTINCT FROM OLD.lifecycle OR
    ST_AsEWKB(NEW.location) IS DISTINCT FROM ST_AsEWKB(OLD.location) OR
    (NEW.current_observation <> OLD.current_observation AND
     (SELECT rental_evidence(fields) FROM offer_observations WHERE id=NEW.current_observation)
     IS DISTINCT FROM
     (SELECT rental_evidence(fields) FROM offer_observations WHERE id=OLD.current_observation)) THEN
   NEW.match_generation := OLD.match_generation+1;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER rental_changed BEFORE UPDATE ON offers FOR EACH ROW EXECUTE FUNCTION rental_changed();

CREATE TABLE rental_reviews (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 source text NOT NULL, external_id text NOT NULL,
 dataset_id text NOT NULL REFERENCES cadastre_datasets,
 observation_id bigint NOT NULL REFERENCES offer_observations,
 fingerprint text NOT NULL, rule_version integer NOT NULL DEFAULT 1,
 action text NOT NULL CHECK(action IN ('confirm','reject','clear')),
 building_id text, unit_id text,
 reviewer text NOT NULL, reason text NOT NULL CHECK(length(btrim(reason)) BETWEEN 5 AND 800),
 reviewed_at timestamptz NOT NULL DEFAULT now(),
 FOREIGN KEY(source,external_id) REFERENCES offers,
 FOREIGN KEY(dataset_id,building_id) REFERENCES cadastre_buildings,
 FOREIGN KEY(dataset_id,building_id,unit_id) REFERENCES cadastre_units,
 CHECK((action='clear')=(building_id IS NULL) AND (unit_id IS NULL OR action='confirm'))
);
CREATE INDEX rental_review_history ON rental_reviews(source,external_id,dataset_id,fingerprint,id DESC);
CREATE INDEX rental_review_property ON rental_reviews(dataset_id,building_id,unit_id);

CREATE VIEW rental_inputs AS
 SELECT o.source,o.external_id,o.current_observation,o.location,c.dataset_id,b.fields,
   md5(jsonb_build_array(1,c.dataset_id,o.match_generation,rental_evidence(b.fields),ST_AsEWKB(o.location))::text) fingerprint,
   b.fields->>'property_type'='Парцел/Терен' land,
   o.location IS NOT NULL AND count(*) OVER (PARTITION BY o.source,ST_AsEWKB(o.location))>1 shared
 FROM offers o JOIN offer_observations b ON b.id=o.current_observation CROSS JOIN cadastre_current c
 WHERE o.source IN ('address','bgproperties') AND o.lifecycle='active';

-- Last confirmation or reset, plus individual candidate rejections since then.
CREATE VIEW rental_resolutions AS
 SELECT i.*,coalesce(d.revision,0) revision,
        CASE WHEN d.action='confirm' THEN d.building_id END building_id,
        CASE WHEN d.action='confirm' THEN d.unit_id END unit_id,
        coalesce(d.rejected,'{}'::text[]) rejected
 FROM rental_inputs i LEFT JOIN LATERAL (
   WITH events AS (SELECT * FROM rental_reviews r WHERE
     (r.source,r.external_id,r.dataset_id,r.fingerprint)=(i.source,i.external_id,i.dataset_id,i.fingerprint)),
   last_choice AS (SELECT * FROM events WHERE action<>'reject' ORDER BY id DESC LIMIT 1)
   SELECT (SELECT max(id) FROM events) revision,l.action,l.building_id,l.unit_id,
          ARRAY(SELECT DISTINCT building_id FROM events WHERE action='reject' AND id>coalesce(l.id,0)) rejected
   FROM (SELECT 1) seed LEFT JOIN last_choice l ON true
 ) d ON true;

CREATE VIEW rental_candidates AS
 SELECT i.source,i.external_id,i.dataset_id,b.building_id,b.address,
   ST_Covers(b.geom,i.location) covers_pin,
   ST_Distance(b.geom::geography,i.location::geography) metres,
   ST_PointOnSurface(b.geom) pt
 FROM rental_resolutions i JOIN cadastre_buildings b ON b.dataset_id=i.dataset_id
 AND b.geom && ST_Expand(i.location,0.001)
 AND ST_DWithin(b.geom::geography,i.location::geography,25)
 WHERE NOT i.land AND i.location IS NOT NULL AND NOT (b.building_id=ANY(i.rejected));

CREATE VIEW rental_map AS
 WITH nearby AS (
   SELECT source,external_id,dataset_id,jsonb_agg(jsonb_build_object(
     'building_id',building_id,'address',address,'covers',covers_pin,'distance',round(metres::numeric,1),
     'lat',ST_Y(pt),'lng',ST_X(pt)) ORDER BY covers_pin DESC,metres,building_id) candidates
   FROM rental_candidates GROUP BY 1,2,3
 )
 SELECT i.source,i.external_id,jsonb_strip_nulls(jsonb_build_object(
  'version',i.dataset_id,'fingerprint',i.fingerprint,'revision',i.revision,'shared',i.shared,
  'status',CASE WHEN i.land THEN 'land' WHEN i.unit_id IS NOT NULL THEN 'unit_confirmed'
   WHEN i.building_id IS NOT NULL THEN 'building_confirmed'
   WHEN i.location IS NULL THEN 'unlocated' WHEN n.candidates IS NULL THEN 'approximate' ELSE 'needs_review' END,
  'building_id',i.building_id,'unit_id',i.unit_id,'lat',ST_Y(ST_PointOnSurface(b.geom)),
  'lng',ST_X(ST_PointOnSurface(b.geom)), 'address',b.address,'rejected',cardinality(i.rejected),
  'candidates',coalesce(n.candidates,'[]'::jsonb))) resolution
 FROM rental_resolutions i LEFT JOIN nearby n USING(source,external_id,dataset_id)
 LEFT JOIN cadastre_buildings b ON b.dataset_id=i.dataset_id AND b.building_id=i.building_id;

-- The singleton drives every spatial lookup. Avoid a 1,330-row planner
-- estimate and unnecessary JIT compilation on freshly restored databases.
ANALYZE cadastre_current;
