CREATE TABLE sources (
    source text PRIMARY KEY,
    owner_name text NOT NULL,
    allowed_scope text NOT NULL,
    fetch_policy text NOT NULL,
    parser_version text NOT NULL,
    expected_cadence interval,
    enabled boolean NOT NULL DEFAULT false,
    last_successful_cursor timestamptz
);

INSERT INTO sources(source,owner_name,allowed_scope,fetch_policy,parser_version)
VALUES ('address','GeoPulse','https://address.bg/rent/sofia/l4451?estateTypes=16,6,1,13,20,28,29,26,22,19,21,25',
        'Manual only. Review terms and robots before collection.','address-v1');

CREATE TABLE ingestion_runs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    source text NOT NULL REFERENCES sources,
    scope_hash text NOT NULL,
    mode text NOT NULL CHECK (mode IN ('collect','replay')),
    started_at timestamptz NOT NULL DEFAULT now(),
    ended_at timestamptz,
    parser_version text NOT NULL,
    observed_at timestamptz,
    page_counts integer[],
    content_hash text,
    artifact_ref text,
    counts jsonb,
    status text NOT NULL CHECK (status IN ('running','complete','failed','superseded')),
    error_code text
);
CREATE UNIQUE INDEX ingestion_retry ON ingestion_runs(source,scope_hash,observed_at,content_hash)
    WHERE status='complete';

CREATE TABLE offer_observations (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    run_id uuid NOT NULL REFERENCES ingestion_runs,
    source text NOT NULL REFERENCES sources,
    external_id text NOT NULL,
    observed_at timestamptz NOT NULL,
    published_at timestamptz,
    canonical_url text NOT NULL,
    fields jsonb NOT NULL,
    content_hash text NOT NULL,
    geo_source text NOT NULL,
    quality text NOT NULL CHECK (quality IN ('approximate','neighborhood','unknown')),
    UNIQUE(run_id, external_id)
);

CREATE TABLE offers (
    source text NOT NULL REFERENCES sources,
    external_id text NOT NULL,
    first_seen timestamptz NOT NULL,
    last_seen timestamptz NOT NULL,
    last_changed timestamptz NOT NULL,
    last_complete_run uuid NOT NULL REFERENCES ingestion_runs,
    missing_count integer NOT NULL DEFAULT 0,
    missing_since timestamptz,
    lifecycle text NOT NULL CHECK (lifecycle IN ('active','withdrawn')),
    current_observation bigint NOT NULL REFERENCES offer_observations,
    property_group uuid,
    location geometry(Point,4326),
    PRIMARY KEY (source,external_id)
);
CREATE INDEX offers_location ON offers USING gist(location);
CREATE INDEX offers_changes ON offers(last_changed,source,external_id);
CREATE VIEW unplaced_offers AS
    SELECT o.*, obs.fields FROM offers o JOIN offer_observations obs ON obs.id=o.current_observation
    WHERE location IS NULL AND lifecycle='active';

CREATE TABLE offer_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    observation_id bigint NOT NULL REFERENCES offer_observations,
    run_id uuid NOT NULL REFERENCES ingestion_runs,
    transition text NOT NULL CHECK (transition IN ('new','price_changed','terms_changed','withdrawn','relisted')),
    old_values jsonb,
    new_values jsonb,
    delivery_state text NOT NULL DEFAULT 'suppressed',
    UNIQUE(observation_id,transition)
);
