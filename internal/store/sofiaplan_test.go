package store

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

// Tests use a rolled-back schema on a single connection, shadowing the public
// tables. No data from a persistent deployment is changed.
func TestBoundaryPublication(t *testing.T) {
	url := os.Getenv("BOUNDARY_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set BOUNDARY_TEST_DATABASE_URL for a disposable PostGIS database")
	}
	ctx := t.Context()
	db, err := pgx.Connect(ctx, url)
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close(context.Background())) }()
	tx, err := db.Begin(ctx)
	require.NoError(t, err)
	defer func() { require.NoError(t, tx.Rollback(context.Background())) }()
	_, err = tx.Exec(ctx, `CREATE SCHEMA boundary_test;
 SET LOCAL search_path=boundary_test,public;
 CREATE TABLE sofiaplan_neighborhoods(id serial primary key,properties jsonb,geom geometry);
 CREATE TABLE map_boundary_publications(revision text PRIMARY KEY,features jsonb,checked_at timestamptz);
 CREATE MATERIALIZED VIEW sofiaplan_neighborhoods_tiles AS
 SELECT geom,properties->>'kvname' AS label,(properties->>'type_kv')::numeric AS score FROM sofiaplan_neighborhoods;`)
	require.NoError(t, err)
	var data []byte
	if file := os.Getenv("BOUNDARY_FIXTURE"); file != "" {
		data, err = os.ReadFile(file)
	} else {
		err = tx.QueryRow(ctx, `SELECT jsonb_build_object('type','FeatureCollection','features',jsonb_agg(jsonb_build_object(
   'properties',jsonb_build_object('id',i,'kvname',CASE WHEN i>305 THEN '---' ELSE 'district '||i END,'type_kv',1),
   'geometry',ST_AsGeoJSON(ST_MakeEnvelope(23.318,42.691,23.322,42.697,4326))::jsonb)))
   FROM generate_series(1,310) i`).Scan(&data)
	}
	require.NoError(t, err)
	q := New(tx)
	require.NoError(t, q.PublishNeighborhoods(ctx, data, "verified"))
	require.Error(t, q.PublishNeighborhoods(ctx, []byte(`{"type":"FeatureCollection","features":[]}`), "empty"))
	// A failure in the tile preview after the new rows have been inserted
	// must restore the previous rows and materialization too.
	var broken []byte
	require.NoError(t, tx.QueryRow(ctx, `SELECT jsonb_build_object('type','FeatureCollection','features',
   jsonb_agg(jsonb_set(item,'{properties,type_kv}','0'::jsonb)))
   FROM jsonb_array_elements($1::jsonb->'features') item`, string(data)).Scan(&broken))
	require.ErrorContains(t, q.PublishNeighborhoods(ctx, broken, "bad"), "tile preview")
	var valid bool
	require.NoError(t, tx.QueryRow(ctx, `SELECT count(*)=305 AND max(score)>0 AND bool_and(label!='---')
    AND (SELECT count(*) FROM map_boundary_publications)=1 FROM sofiaplan_neighborhoods_tiles`).Scan(&valid))
	require.True(t, valid)
}
