-- Publish service-day shapes, patterns and platforms as a single revision.
-- The compressed response is prepared once. PostGIS stores the same platforms
-- alongside it for proximity reports, without republishing the raw GTFS feed.
CREATE TABLE surface_snapshots (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    service_date date NOT NULL,
    feed_start date NOT NULL,
    feed_end date NOT NULL,
    retrieved_at timestamptz NOT NULL,
    sha256 text NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    payload_gzip bytea NOT NULL,
    CHECK (service_date BETWEEN feed_start AND feed_end),
    UNIQUE (service_date, sha256)
);
CREATE TABLE surface_publication (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    active bigint REFERENCES surface_snapshots,
    previous bigint REFERENCES surface_snapshots,
    paused boolean NOT NULL DEFAULT false
);
INSERT INTO surface_publication DEFAULT VALUES;
CREATE TABLE surface_stops (
    snapshot_id bigint REFERENCES surface_snapshots ON DELETE CASCADE,
    stop_id text NOT NULL,
    stop_name text NOT NULL CHECK (btrim(stop_name) <> ''),
    mode text NOT NULL CHECK (mode IN ('tram','trolleybus','bus')),
    geom geometry(Point,4326) NOT NULL,
    PRIMARY KEY (snapshot_id,stop_id)
);
CREATE INDEX surface_stops_geom ON surface_stops USING gist(geom);
