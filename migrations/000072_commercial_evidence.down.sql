DROP VIEW current_commercial_evidence;
DROP TRIGGER check_commercial_location ON listing_location_evidence;
DROP FUNCTION guard_commercial_location();
DROP FUNCTION commercial_road_check(text,text);
ALTER TABLE listing_location_evidence DROP COLUMN commercial,
 DROP COLUMN commercial_observation_id, DROP COLUMN commercial_checked_at;
DROP FUNCTION commercial_attributes_valid(jsonb,jsonb);
DROP FUNCTION commercial_field_valid(jsonb,text);
DROP FUNCTION commercial_street_valid(jsonb);
DROP FUNCTION commercial_street_dataset(text,text);
DROP FUNCTION commercial_header_matches(text,text);
