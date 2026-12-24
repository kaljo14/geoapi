package metro

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/neofyis/geopulse/internal/metrofeed"
	"github.com/neofyis/geopulse/internal/store"
	"github.com/stretchr/testify/require"
)

// Use a disposable PostGIS database and a unique schema per run. Every pooled
// connection must resolve the test schema first, with public for PostGIS only.
func publicationDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("METRO_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set METRO_TEST_DATABASE_URL to a disposable database with PostGIS")
	}
	ctx := t.Context()
	schema := fmt.Sprintf("metro_test_%d", time.Now().UnixNano())
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	cfg.ConnConfig.RuntimeParams["search_path"] = schema + ",public"
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(db.Close)
	identifier := pgx.Identifier{schema}.Sanitize()
	_, err = db.Exec(ctx, "CREATE SCHEMA "+identifier)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.Exec(context.Background(), "DROP SCHEMA "+identifier+" CASCADE")
		if err != nil {
			t.Error(err)
		}
	})
	var current string
	require.NoError(t, db.QueryRow(ctx, "SELECT current_schema()").Scan(&current))
	require.Equal(t, schema, current)
	return db
}

func metroMigration(t *testing.T, db *pgxpool.Pool, direction string) {
	t.Helper()
	sql, err := os.ReadFile("../../migrations/000063_metro_snapshots." + direction + ".sql")
	require.NoError(t, err)
	_, err = db.Exec(t.Context(), string(sql))
	require.NoError(t, err)
}

func TestMetroCleanInstall(t *testing.T) {
	db := publicationDB(t)
	metroMigration(t, db, "up")
	rows, err := store.New(db).GetMetroStations(t.Context())
	require.NoError(t, err)
	require.Empty(t, rows)
	metroMigration(t, db, "down")
}

func decemberFeed(t *testing.T) Feed {
	t.Helper()
	path := os.Getenv("SOFIA_GTFS_ZIP")
	want := "2ff2fd1fa2cc727c2a0a652aec9c324d39feaed4826b7d10021c33613cf0dfc3"
	if path == "" {
		path = "../../testdata/metro/sofia-20261224.zip"
		want = "457bfd6229532e10fc7d63c575984e5291f413c037ca09d0664193bd21002de5"
	}
	when := time.Date(2026, 12, 23, 22, 30, 0, 0, time.UTC)
	first, err := Stage(t.Context(), path, when)
	require.NoError(t, err)
	require.Equal(t, "2026-12-24", first.Day)
	require.Equal(t, want, first.SHA256)
	return first
}

func TestStageDecemberFeed(t *testing.T) {
	first := decemberFeed(t)
	require.Len(t, first.Data.Stops, 63)
	require.Len(t, first.Data.Shapes, 8)
}

func TestMetroPublication(t *testing.T) {
	db := publicationDB(t)
	ctx := t.Context()
	exec := func(sql string) {
		t.Helper()
		_, err := db.Exec(ctx, sql)
		require.NoError(t, err)
	}
	check := func(sql string) {
		t.Helper()
		var pass bool
		require.NoError(t, db.QueryRow(ctx, sql).Scan(&pass))
		require.True(t, pass, sql)
	}
	// Include a legacy source and a surface stop, leave M2–4 absent to
	// exercise clean installs using the same migration.
	exec(`
	CREATE TABLE "metro_line_M1"(shape_id text, color text, weight bigint, geometry geometry(LineString,4326));
	INSERT INTO "metro_line_M1" VALUES ('old','red',5,ST_GeomFromText('LINESTRING(23.2 42.6,23.3 42.7)',4326));
	CREATE TABLE gtfs_stops(stop_id text PRIMARY KEY, stop_name text, geom geometry(Point,4326));
	INSERT INTO gtfs_stops VALUES ('A1','surface',ST_SetSRID(ST_Point(23.2,42.6),4326)),
	                            ('OLD','old station',ST_SetSRID(ST_Point(23.3,42.7),4326));
	CREATE TABLE gtfs_stop_times AS SELECT 'OLD'::text AS stop_id, 'trip'::text AS trip_id;
	CREATE TABLE gtfs_trips AS SELECT 'trip'::text AS trip_id, 'M1'::text AS route_id;
	CREATE TABLE gtfs_routes AS SELECT 'M1'::text AS route_id, '1'::text AS route_type,
	                                  'FF0000'::text AS route_color, 'FFFFFF'::text AS route_text_color;`)
	metroMigration(t, db, "up")
	check(`SELECT count(*)=1 AND bool_and(shape_id='old' AND NOT shared) FROM "metro_line_M1"`)
	check(`SELECT count(*)=0 FROM "metro_line_M4"`)
	q := store.New(db)
	stations := func() []store.MetroStationRow {
		t.Helper()
		rows, err := q.GetMetroStations(ctx)
		require.NoError(t, err)
		return rows
	}
	before, err := q.GetTransitStops(ctx)
	require.NoError(t, err)
	legacy := stations()
	require.Len(t, legacy, 1)
	require.Equal(t, "OLD", legacy[0].StopID)
	require.Empty(t, legacy[0].Revision)
	require.Error(t, Rollback(ctx, db))

	when := time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC)
	first := decemberFeed(t)
	s := first.Data
	first.Retrieved = when
	require.NoError(t, Publish(ctx, db, first))
	require.NoError(t, Publish(ctx, db, first))
	check(`SELECT count(*)=1 FROM metro_snapshots`)
	check(`SELECT active IS NOT NULL AND previous IS NULL FROM metro_publication`)
	check(`SELECT count(*)=63 AND count(DISTINCT stop_id)=50 FROM metro_stations`)
	check(`SELECT count(*)=4 AND count(*) FILTER(WHERE shared)=2 AND bool_and(shape_id<>'old') FROM "metro_line_M1"`)
	check(`SELECT count(*)=2 AND bool_and(NOT shared) FROM "metro_line_M3"`)
	check(`SELECT NOT ST_Equals((SELECT ST_Union(geometry) FROM "metro_line_M1"),
	                            (SELECT ST_Union(geometry) FROM "metro_line_M2"))`)

	tile := func(revision string) []byte {
		t.Helper()
		var raw []byte
		// 8/144/94 contains all four Sofia routes.
		require.NoError(t, db.QueryRow(ctx, `SELECT metro_network(8,144,94,$1::json)`, revision).Scan(&raw))
		for _, line := range []string{"M1", "M2", "M3", "M4"} {
			require.Contains(t, string(raw), "metro_line_"+line)
		}
		return raw
	}
	published := stations()
	require.Len(t, published, 63)
	for _, station := range published {
		require.NotEqual(t, "OLD", station.StopID)
		require.Equal(t, first.Day, station.ServiceDate)
		require.NotEmpty(t, station.Revision)
		require.Equal(t, published[0].Revision, station.Revision)
	}
	rev := fmt.Sprintf(`{"revision":%q}`, published[0].Revision)
	original := tile("{}")
	check(`SELECT octet_length(metro_network(8,144,94,'{"revision":"missing"}'))=0`)

	// Force post-insert geometry validation to fail. The partial revision
	// must be absent and both station and tile readers must remain on first.
	next := Feed{Day: first.Day, Retrieved: when.Add(time.Hour), SHA256: strings.Repeat("b", 64)}
	next.Data = &metrofeed.Snapshot{Version: s.Version, Stops: slices.Clone(s.Stops), Shapes: s.Shapes}
	next.Data.Stops[0].Lat += .1
	require.ErrorContains(t, Publish(ctx, db, next), "disconnected")
	check(`SELECT count(*)=1 FROM metro_snapshots`)
	check(`SELECT count(*)=63 FROM metro_stations`)
	require.Equal(t, original, tile("{}"))
	require.Equal(t, published, stations())

	next.Data.Stops[0] = s.Stops[0]
	for i := range next.Data.Stops {
		next.Data.Stops[i].Color = "FA12AC"
	}
	require.NoError(t, Publish(ctx, db, next))
	check(`SELECT bool_and(route_color='FA12AC') FROM metro_stations WHERE snapshot_id=(SELECT active FROM metro_publication)`)
	require.Contains(t, string(tile("{}")), "#FA12AC")
	require.NotEqual(t, published[0].Revision, stations()[0].Revision)
	require.Equal(t, original, tile(rev))
	require.ErrorContains(t, Publish(ctx, db, first), "stale")
	require.NoError(t, Rollback(ctx, db))
	require.ErrorContains(t, Publish(ctx, db, next), "paused")
	require.Equal(t, original, tile("{}"))
	check(`SELECT paused AND active<>previous FROM metro_publication`)
	require.Equal(t, published, stations())
	after, err := q.GetTransitStops(ctx)
	require.NoError(t, err)
	require.Equal(t, before, after)

	metroMigration(t, db, "down")
	check(`SELECT count(*)=1 AND bool_and(shape_id='old') FROM "metro_line_M1"`)
	check(`SELECT to_regclass(current_schema()||'.metro_publication') IS NULL
	         AND to_regclass(current_schema()||'."metro_line_M4"') IS NULL`)
}
