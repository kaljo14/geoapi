CREATE INDEX IF NOT EXISTS ingestion_runs_latest_source ON ingestion_runs(source,started_at DESC);
CREATE INDEX IF NOT EXISTS ingestion_runs_activity ON ingestion_runs(source,observed_at DESC)
    WHERE status='complete' AND mode='collect';
CREATE INDEX IF NOT EXISTS offer_events_run ON offer_events(run_id,id DESC);
CREATE INDEX IF NOT EXISTS offer_observations_listing ON offer_observations(source,external_id,observed_at DESC);
