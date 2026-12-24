-- Unchanged Imot rows reference immutable observations from earlier scans.
-- New and changed rows are already keyed by offer_observations.run_id.
-- Existing sparse runs cannot be reconstructed from today's offers.
CREATE TABLE scan_reused_observations (
    run_id uuid PRIMARY KEY REFERENCES ingestion_runs(id),
    observation_ids bigint[] NOT NULL CHECK (
        cardinality(observation_ids) > 0 AND array_ndims(observation_ids) = 1
        AND array_lower(observation_ids, 1) = 1
        AND array_position(observation_ids, NULL) IS NULL
    )
);

-- A dedicated publisher may already be provisioned on an existing install.
DO $$
BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'rental_publisher'
               AND has_table_privilege(oid, 'offer_observations', 'INSERT')) THEN
        GRANT INSERT ON scan_reused_observations TO rental_publisher;
    END IF;
END $$;
