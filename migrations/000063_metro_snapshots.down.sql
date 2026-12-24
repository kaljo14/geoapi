DROP FUNCTION metro_network(integer,integer,integer,json);
DO $$
DECLARE
    route text;
    legacy text;
BEGIN
    FOREACH route IN ARRAY ARRAY['M1','M2','M3','M4'] LOOP
        legacy := 'metro_legacy_' || route;
        EXECUTE format('DROP VIEW %I', 'metro_line_' || route);
        IF to_regclass(format('%I.%I', current_schema(), legacy)) IS NOT NULL THEN
            EXECUTE format('ALTER TABLE %I RENAME TO %I', legacy, 'metro_line_' || route);
        END IF;
    END LOOP;
END $$;
DROP TABLE metro_legacy_stations, metro_publication, metro_segments, metro_stations, metro_snapshots;
