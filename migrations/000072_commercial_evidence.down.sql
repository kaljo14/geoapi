-- An older worker can rewrite a byte-identical pre-upgrade claim after
-- these triggers are gone. Preserve the review history and append a
-- withdrawal only for an already invalidated commercial approval.
-- Leave current approvals, rule releases and other markets alone.
INSERT INTO listing_location_reviews(source,external_id,observation_id,fingerprint,rule,dataset_id,building_id,
 property_group,donor_source,donor_id,donor_observation,evidence_hash,pt,decision,reviewer,reason)
SELECT r.source,r.external_id,r.observation_id,r.fingerprint,r.rule,r.dataset_id,r.building_id,
 r.property_group,r.donor_source,r.donor_id,r.donor_observation,r.evidence_hash,r.pt,
 'remove','migration-72-down','Prior approval superseded by commercial evidence. Recheck before release.'
FROM latest_location_reviews r
JOIN offer_observations b ON b.id=r.observation_id
JOIN listing_location_evidence e ON (e.source,e.external_id,e.observation_id)=(r.source,r.external_id,r.observation_id)
WHERE r.source IN ('imot','imot_sale') AND r.decision='approve'
  AND imot_commercial_offer(b.canonical_url,b.fields->>'property_type')
  AND e.evidence ?| ARRAY['road_check','road_revision']
  AND r.evidence_hash IS DISTINCT FROM md5(e.evidence::text);

DROP VIEW current_commercial_evidence;
DROP TRIGGER expire_road_reviews ON cadastre_current;
DROP FUNCTION expire_road_reviews();
DROP TRIGGER preserve_road_review ON listing_location_evidence;
DROP FUNCTION preserve_road_review();
DROP TRIGGER check_commercial_location ON listing_location_evidence;
DROP FUNCTION guard_commercial_location();
-- Do not restore superseded approvals or clear recorded disputes.
DROP FUNCTION imot_commercial_offer(text,text);
DROP FUNCTION commercial_road_check(text,text);
ALTER TABLE listing_location_evidence DROP COLUMN commercial,
 DROP COLUMN commercial_observation_id, DROP COLUMN commercial_checked_at;
DROP FUNCTION commercial_attributes_valid(jsonb,jsonb);
DROP FUNCTION commercial_field_valid(jsonb,text);
DROP FUNCTION commercial_street_valid(jsonb);
DROP FUNCTION commercial_street_dataset(text,text);
DROP FUNCTION commercial_header_matches(text,text);
