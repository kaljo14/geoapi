DROP VIEW rental_history, rental_baselines;
DROP TABLE bgproperties_baseline;
-- Retain any collected observations, source and events for a future upgrade.
DELETE FROM sources WHERE source='bgproperties' AND NOT EXISTS
    (SELECT FROM ingestion_runs WHERE source='bgproperties');
