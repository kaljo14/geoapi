-- Only published operating service belongs here. Neither the surface feed nor
-- the planning overlay is an input to these relations.
CREATE TABLE metro_snapshots (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    service_date date NOT NULL,
    retrieved_at timestamptz NOT NULL,
    feed_version text NOT NULL,
    sha256 text NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    UNIQUE (service_date, sha256)
);
CREATE TABLE metro_publication (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    active bigint REFERENCES metro_snapshots,
    previous bigint REFERENCES metro_snapshots,
    paused boolean NOT NULL DEFAULT false
);
INSERT INTO metro_publication DEFAULT VALUES;

CREATE TABLE metro_stations (
    snapshot_id bigint REFERENCES metro_snapshots ON DELETE CASCADE,
    line text NOT NULL,
    stop_id text NOT NULL,
    stop_name text NOT NULL,
    route_color text NOT NULL,
    route_text_color text NOT NULL,
    geom geometry(Point,4326) NOT NULL,
    PRIMARY KEY (snapshot_id, line, stop_id)
);
CREATE TABLE metro_segments (
    snapshot_id bigint REFERENCES metro_snapshots ON DELETE CASCADE,
    line text NOT NULL,
    shape_id text NOT NULL,
    shared boolean NOT NULL,
    reversed boolean NOT NULL, -- restore GTFS direction after orienting common track for tiles
    color text NOT NULL,
    geometry geometry(LineString,4326) NOT NULL,
    PRIMARY KEY (snapshot_id, line, shape_id, shared)
);

-- Bootstrap once from the pre-migration feed. A bare install has only gtfs_stops.
CREATE TABLE metro_legacy_stations AS
    SELECT stop_id, stop_name, geom, line, route_color, route_text_color
    FROM metro_stations WITH NO DATA;
DO $$
BEGIN
    IF (SELECT count(*) FROM pg_class WHERE relnamespace=current_schema()::regnamespace
        AND relname IN ('gtfs_stops','gtfs_stop_times','gtfs_trips','gtfs_routes')) = 4 THEN
        INSERT INTO metro_legacy_stations
        SELECT DISTINCT s.stop_id, coalesce(s.stop_name,''), s.geom, r.route_id,
               coalesce(r.route_color,''), coalesce(r.route_text_color,'')
        FROM gtfs_stops s
        JOIN gtfs_stop_times st ON st.stop_id=s.stop_id
        JOIN gtfs_trips t ON t.trip_id=st.trip_id
        JOIN gtfs_routes r ON r.route_id=t.route_id
        WHERE r.route_type='1' AND s.geom IS NOT NULL;
    END IF;
END $$;

-- Keep the four Martin source names and the original snapshot until the
-- first successful publication. Clean installs may lack the legacy tables.
DO $$
DECLARE
    route text;
    src text;
    legacy text;
    fallback text;
BEGIN
    FOREACH route IN ARRAY ARRAY['M1','M2','M3','M4'] LOOP
        src := 'metro_line_' || route;
        legacy := 'metro_legacy_' || route;
        fallback := '';
        IF to_regclass(format('%I.%I', current_schema(), src)) IS NOT NULL THEN
            EXECUTE format('ALTER TABLE %I RENAME TO %I', src, legacy);
            fallback := format(' UNION ALL SELECT shape_id, color, weight, geometry, false
                FROM %I WHERE (SELECT active IS NULL FROM metro_publication)', legacy);
        END IF;
        EXECUTE format('CREATE VIEW %I AS
            SELECT shape_id, color, 5::bigint AS weight, geometry, shared
            FROM metro_segments WHERE snapshot_id = (SELECT active FROM metro_publication)
              AND line = %L %s', src, route, fallback);
    END LOOP;
END $$;

-- Query-aware Martin source. A browser keeps the same revision as its stop
-- response, including while a new snapshot replaces yesterday's service.
CREATE FUNCTION metro_network(z integer, x integer, y integer, query json)
RETURNS bytea LANGUAGE sql STABLE PARALLEL SAFE AS $$
    WITH tile AS (SELECT ST_TileEnvelope(z,x,y) AS bounds),
    features AS (
        SELECT line, shape_id, color, 5::bigint AS weight, shared,
               ST_AsMVTGeom(ST_Transform(geometry,3857), bounds, 4096, 64) AS geom
        FROM metro_segments, tile
        WHERE snapshot_id = CASE WHEN query->>'revision' IS NULL
            THEN (SELECT active FROM metro_publication)
            ELSE (SELECT id FROM metro_snapshots WHERE id::text = query->>'revision')
          END
          AND geometry && ST_Transform(ST_TileEnvelope(z,x,y,margin => 64.0/4096),4326)
    ), layers AS (
        SELECT line, ST_AsMVT(features, 'metro_line_' || line, 4096, 'geom') AS mvt
        FROM features WHERE geom IS NOT NULL GROUP BY line
    )
    SELECT COALESCE(string_agg(mvt, ''::bytea ORDER BY line), ''::bytea) FROM layers
$$;
