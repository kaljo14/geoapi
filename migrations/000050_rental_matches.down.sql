DROP VIEW rental_map, rental_candidates, rental_resolutions, rental_inputs;
DROP TABLE rental_reviews;
DROP TRIGGER rental_changed ON offers;
DROP FUNCTION rental_changed(), rental_evidence(jsonb);
ALTER TABLE offers DROP COLUMN match_generation;
