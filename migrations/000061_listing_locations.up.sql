-- Only the current property-scoped evidence is retained. Neither a gallery
-- refresh nor a review mutates source observations or the original pin.
CREATE TABLE listing_location_evidence (
 source text NOT NULL CHECK (source IN ('imot','imot_sale')),
 external_id text NOT NULL,
 observation_id bigint NOT NULL,
 evidence jsonb NOT NULL CHECK (evidence->>'category' IN
   ('missing','generic','street','building','point','address','conflict','unavailable')),
 checked_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(source,external_id),
 FOREIGN KEY(source,external_id) REFERENCES offers ON DELETE CASCADE
);
CREATE INDEX listing_location_point ON listing_location_evidence ((evidence->'point'))
 WHERE evidence ? 'point';
CREATE INDEX location_group_members ON offers(property_group) WHERE property_group IS NOT NULL;

CREATE FUNCTION location_district(label text) RETURNS text
LANGUAGE sql IMMUTABLE STRICT AS $$
 SELECT regexp_replace(regexp_replace(lower(trim(label)),'^(ж[.]?к|кв)[.]? +',''),'[ .-]','','g')
$$;

-- An exact suffix, including house number and letter, after the last comma.
-- The existing GIN index narrows candidates before that final equality test.
CREATE FUNCTION location_street(label text) RETURNS text
LANGUAGE sql IMMUTABLE STRICT AS $$
 SELECT trim(cadastre_words(regexp_replace(label,'^.*,','')))
$$;

-- This view is for offline review only. Never run address searches on map requests.
CREATE VIEW listing_location_candidates AS
WITH targets AS MATERIALIZED (
 SELECT o.source,o.external_id,o.current_observation AS observation_id,o.property_group,
        b.canonical_url,b.fields->>'neighborhood' AS district,e.evidence,
        CASE WHEN e.evidence ? 'point' THEN ST_SetSRID(ST_MakePoint(
          (e.evidence->'point'->>0)::float8,(e.evidence->'point'->>1)::float8),4326) END AS portal_point
 FROM offers o JOIN offer_observations b ON b.id=o.current_observation
 LEFT JOIN listing_location_evidence e ON e.source=o.source AND e.external_id=o.external_id
   AND e.observation_id=o.current_observation
 WHERE o.lifecycle='active' AND o.location IS NULL AND o.missing_count=0
   AND o.source NOT LIKE '%\_oblast\_sale'
   AND (o.property_group IS NOT NULL OR e.evidence->>'category' IN ('building','address','point','conflict'))
), matched AS (
 SELECT t.*,c.dataset_id,h.hits,h.building_id,h.building_point,
        d.donors,d.donor_source,d.donor_id,d.donor_observation,d.donor_point
 FROM targets t LEFT JOIN cadastre_current c ON true
 LEFT JOIN LATERAL (
   SELECT count(*) hits,min(building_id) building_id,(array_agg(pt))[1] building_point
   FROM (SELECT b.building_id, ST_PointOnSurface(b.geom) pt
      FROM cadastre_buildings b WHERE b.dataset_id=c.dataset_id
      AND (t.evidence ? 'building' OR t.evidence ? 'address')
      AND (NOT (t.evidence ? 'building') OR b.building_id=t.evidence->>'building')
      AND (NOT (t.evidence ? 'address') OR
        (to_tsvector('simple',cadastre_words(b.address)) @@ plainto_tsquery('simple',cadastre_words(t.evidence->>'address'))
         AND location_street(b.address)=location_street(t.evidence->>'address')
         AND location_street(t.evidence->>'address') ~ '^(ул|бул|пл) .+ [0-9]+[а-яa-z]?$'))
      LIMIT 2) found
 ) h ON true
 LEFT JOIN LATERAL (
   -- property_group is assigned only by an explicit identity review.
   SELECT count(*) donors,min(x.source) donor_source,min(x.external_id) donor_id,
          min(x.current_observation) donor_observation,(array_agg(x.location))[1] donor_point
   FROM offers x WHERE t.property_group IS NOT NULL AND x.property_group=t.property_group
     AND x.location IS NOT NULL AND x.lifecycle='active' AND x.missing_count=0
     AND split_part(x.source,'_',1)<>split_part(t.source,'_',1)
     AND substring(x.source from '_.*$') IS NOT DISTINCT FROM substring(t.source from '_.*$')
 ) d ON true
), proposed AS (
 SELECT m.*,coalesce(building_point,portal_point,donor_point) AS pt,
   CASE WHEN evidence ? 'building' THEN 'cadastre-id-v1'
        WHEN evidence ? 'address' THEN 'street-number-v1'
        WHEN portal_point IS NOT NULL THEN 'property-point-v1' ELSE 'reviewed-group-v1' END AS rule
 FROM matched m
), checked AS (
 SELECT p.*,CASE
   WHEN evidence->>'category'='conflict' THEN 'conflicting evidence'
   WHEN hits>1 OR donors>1 THEN 'ambiguous match'
   WHEN (evidence ? 'building' OR evidence ? 'address') AND hits<>1 THEN 'unmatched address or ID'
   WHEN pt IS NULL THEN 'no point'
   WHEN NOT ST_Covers(ST_MakeEnvelope(23.1,42.55,23.65,42.86,4326),pt) THEN 'outside Sofia'
   WHEN NOT ST_DWithin(pt::geography,portal_point::geography,80)
     OR NOT ST_DWithin(pt::geography,donor_point::geography,80) THEN 'conflicting positions'
   WHEN (SELECT count(*) FROM sofiaplan_neighborhoods n
         WHERE location_district(n.properties->>'kvname')=location_district(p.district))<>1
     OR NOT EXISTS (SELECT FROM sofiaplan_neighborhoods n
         WHERE location_district(n.properties->>'kvname')=location_district(p.district)
         AND ST_Covers(n.geom,pt)) THEN 'check district'
   WHEN EXISTS (SELECT FROM proposed other WHERE other.pt && p.pt
         AND location_district(other.district) IS DISTINCT FROM location_district(p.district))
     THEN 'repeated in different districts'
   ELSE 'pending' END AS validation
 FROM proposed p
)
SELECT checked.*,md5(jsonb_build_array(rule,source,external_id,observation_id,property_group,
  dataset_id,building_id,evidence,donor_source,donor_id,donor_observation,ST_AsEWKB(pt))::text) fingerprint
FROM checked;

CREATE TABLE listing_location_reviews (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 source text NOT NULL, external_id text NOT NULL, observation_id bigint NOT NULL,
 fingerprint text NOT NULL, rule text NOT NULL, dataset_id text, building_id text,
 property_group uuid, donor_source text, donor_id text, donor_observation bigint,
 evidence_hash text, pt geometry(Point,4326),
 decision text NOT NULL CHECK (decision IN ('approve','reject','remove')),
 reviewer text NOT NULL CHECK (btrim(reviewer)<>''), reason text NOT NULL CHECK (btrim(reason)<>''),
 reviewed_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX listing_location_review_latest ON listing_location_reviews(source,external_id,id DESC);
CREATE TABLE listing_location_releases (
 rule text PRIMARY KEY, reviewer text NOT NULL CHECK (btrim(reviewer)<>''),
 released_at timestamptz NOT NULL DEFAULT now()
);

CREATE FUNCTION review_listing_location(target text, action text, actor text, note text)
RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 IF action='remove' THEN
   INSERT INTO listing_location_reviews(source,external_id,observation_id,fingerprint,rule,dataset_id,building_id,
     property_group,donor_source,donor_id,donor_observation,evidence_hash,pt,decision,reviewer,reason)
   SELECT source,external_id,observation_id,fingerprint,rule,dataset_id,building_id,property_group,
     donor_source,donor_id,donor_observation,evidence_hash,pt,action,actor,note
   FROM listing_location_reviews WHERE fingerprint=target AND decision='approve'
   ORDER BY id DESC LIMIT 1;
 ELSE
   INSERT INTO listing_location_reviews(source,external_id,observation_id,fingerprint,rule,dataset_id,building_id,
     property_group,donor_source,donor_id,donor_observation,evidence_hash,pt,decision,reviewer,reason)
   SELECT source,external_id,observation_id,fingerprint,rule,dataset_id,building_id,property_group,
      donor_source,donor_id,donor_observation,md5(evidence::text),pt,action,actor,note
   FROM listing_location_candidates WHERE fingerprint=target AND (action='reject' OR validation='pending');
 END IF;
 IF NOT FOUND THEN RAISE EXCEPTION 'Missing, changed or ineligible location candidate'; END IF;
 IF action='reject' THEN
   DELETE FROM listing_location_releases WHERE rule IN (SELECT rule FROM listing_location_reviews WHERE fingerprint=target);
 END IF;
END $$;

CREATE VIEW latest_location_reviews AS
 SELECT DISTINCT ON (source,external_id) * FROM listing_location_reviews ORDER BY source,external_id,id DESC;

CREATE FUNCTION release_location_rule(target text,actor text) RETURNS void LANGUAGE plpgsql AS $$
DECLARE total int; approved int;
BEGIN
 SELECT count(*),count(*) FILTER(WHERE r.decision='approve') INTO total,approved
 FROM listing_location_candidates c LEFT JOIN latest_location_reviews r USING(source,external_id,fingerprint)
 WHERE c.rule=target AND c.validation='pending';
 IF total=0 OR approved<least(100,total) OR EXISTS (
   SELECT FROM listing_location_reviews WHERE rule=target AND decision='reject'
 ) THEN RAISE EXCEPTION 'Rule needs review or has a rejected proposal'; END IF;
 INSERT INTO listing_location_releases(rule,reviewer) VALUES(target,actor);
END $$;

-- The interactive path reads approved points only. Eligibility expires on
-- changes to the target, its evidence, the source of a shared pin or the dataset.
CREATE VIEW located_offers AS
 SELECT o.source,o.external_id,o.first_seen,o.last_seen,o.last_changed,o.last_complete_run,
   o.missing_count,o.missing_since,o.lifecycle,o.current_observation,o.property_group,o.match_generation,
   coalesce(o.location,r.pt) AS location,r.rule AS location_rule
 FROM offers o LEFT JOIN (
   SELECT a.* FROM latest_location_reviews a JOIN listing_location_releases USING(rule)
   LEFT JOIN listing_location_evidence e ON (e.source,e.external_id,e.observation_id)=(a.source,a.external_id,a.observation_id)
   LEFT JOIN cadastre_current c ON true
   WHERE a.decision='approve' AND a.dataset_id IS NOT DISTINCT FROM c.dataset_id
   AND a.evidence_hash IS NOT DISTINCT FROM md5(e.evidence::text)
   AND (NOT coalesce(e.evidence ? 'point',false) OR NOT EXISTS (
     SELECT FROM listing_location_evidence x
     JOIN offers other ON (other.source,other.external_id,other.current_observation)=(x.source,x.external_id,x.observation_id)
     JOIN offer_observations b ON b.id=x.observation_id
     JOIN offer_observations current_obs ON current_obs.id=a.observation_id
     WHERE x.evidence ? 'point' AND x.evidence->'point'=e.evidence->'point' AND other.lifecycle='active'
       AND location_district(b.fields->>'neighborhood') IS DISTINCT FROM location_district(current_obs.fields->>'neighborhood')
   ))
   AND (a.donor_source IS NULL OR EXISTS (SELECT FROM offers d
    WHERE (d.source,d.external_id,d.current_observation,d.property_group)=
          (a.donor_source,a.donor_id,a.donor_observation,a.property_group)
    AND d.lifecycle='active' AND d.missing_count=0 AND d.location IS NOT NULL))
 ) r ON (o.source,o.external_id,o.current_observation)=(r.source,r.external_id,r.observation_id)
   AND o.property_group IS NOT DISTINCT FROM r.property_group AND o.lifecycle='active'
   AND o.missing_count=0 AND o.location IS NULL;
