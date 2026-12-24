-- Keep the reviewed identity with the evidence even if the live pin is later removed.
CREATE TABLE business_observations (
    place_id text NOT NULL,
    name text NOT NULL,
    category text NOT NULL,
    previous_at timestamptz NOT NULL,
    observed_at timestamptz NOT NULL CHECK (observed_at > previous_at),
    issuer text NOT NULL,
    source_url text NOT NULL,
    source_reference text NOT NULL,
    evidence text NOT NULL,
    metres double precision CHECK (metres >= 0 AND metres < 'Infinity'::double precision),
    corroboration text,
    file_sha256 text NOT NULL CHECK (file_sha256 ~ '^[0-9a-f]{64}$'),
    recorded_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (place_id, observed_at),
    UNIQUE (issuer, source_reference, observed_at)
);
REVOKE ALL ON business_observations FROM PUBLIC;
