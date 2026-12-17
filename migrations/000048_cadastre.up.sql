CREATE TABLE cadastre_datasets (
    id text PRIMARY KEY,
    source text NOT NULL CHECK (btrim(source) <> ''),
    effective_date date NOT NULL
);

CREATE TABLE cadastre_current (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    dataset_id text NOT NULL REFERENCES cadastre_datasets
);

CREATE TABLE cadastre_buildings (
    dataset_id text NOT NULL REFERENCES cadastre_datasets,
    building_id text NOT NULL CHECK (building_id ~ '^[0-9]+(\.[0-9]+){3}$'),
    address text,
    geom geometry(MultiPolygon, 4326) NOT NULL CHECK (NOT ST_IsEmpty(geom) AND ST_IsValid(geom)),
    PRIMARY KEY (dataset_id, building_id)
);

CREATE INDEX cadastre_buildings_geom ON cadastre_buildings USING gist (geom);

CREATE TABLE cadastre_units (
    dataset_id text NOT NULL,
    building_id text NOT NULL,
    unit_id text NOT NULL CHECK (unit_id ~ '^[0-9]+(\.[0-9]+){4}$'),
    kind text NOT NULL CHECK (kind IN ('apartment', 'retail')),
    entrance text,
    floor text,
    number text,
    area numeric CHECK (area > 0 AND area < 'Infinity'::numeric),
    PRIMARY KEY (dataset_id, building_id, unit_id),
    FOREIGN KEY (dataset_id, building_id) REFERENCES cadastre_buildings,
    CHECK (regexp_replace(unit_id, '\.[0-9]+$', '') = building_id)
);
