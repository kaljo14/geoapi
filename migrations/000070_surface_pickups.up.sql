-- NULL keeps an older publication readable until it is restaged.
ALTER TABLE surface_snapshots ADD COLUMN service_hours smallint
    CHECK (service_hours BETWEEN 24 AND 48);

-- Trip numbers are unique only within a snapshot. Restrict joins by
-- snapshot and stop first, then count distinct trips across nearby stops.
CREATE TABLE surface_pickups (
    snapshot_id bigint NOT NULL,
    stop_id text NOT NULL,
    service_hour smallint NOT NULL CHECK (service_hour BETWEEN 0 AND 47),
    trip_no integer NOT NULL CHECK (trip_no >= 0),
    route_id text NOT NULL CHECK (route_id <> ''),
    PRIMARY KEY (snapshot_id, stop_id, service_hour, trip_no),
    FOREIGN KEY (snapshot_id, stop_id) REFERENCES surface_stops ON DELETE CASCADE
);
