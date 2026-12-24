package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/neofyis/geopulse/migrations"
	"github.com/stretchr/testify/require"
)

func TestReusedObservationMembership(t *testing.T) {
	raw := os.Getenv("INGEST_TEST_PORT")
	if raw == "" {
		t.Skip("set INGEST_TEST_PORT for marked disposable PostGIS")
	}
	port, err := strconv.ParseUint(raw, 10, 16)
	require.NoError(t, err)
	ctx := t.Context()
	db, err := connect(ctx, uint(port))
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close(ctx)) }()
	exec := func(stmt string, args ...any) {
		t.Helper()
		_, err := db.Exec(ctx, stmt, args...)
		require.NoError(t, err)
	}
	schema := fmt.Sprintf("test_membership_%d", time.Now().UnixNano())
	exec("CREATE SCHEMA " + schema)
	defer exec("DROP SCHEMA " + schema + " CASCADE")
	exec("SET search_path=" + schema + ",public")
	for _, file := range []string{"000045_offer_ingestion", "000062_scan_reused_observations"} {
		sql, err := migrations.FS.ReadFile(file + ".up.sql")
		require.NoError(t, err)
		exec(string(sql))
	}
	p := imotOblast
	exec(`INSERT INTO sources(source,owner_name,allowed_scope,fetch_policy,parser_version)
 VALUES ($1,'test',$2,'fixture',$3)`, p.key, p.search, p.version)
	start := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)
	publish := func(hours, total int, rows ...observation) (counts, error) {
		return p.process(ctx, db, "collect", true, func() (*scan, error) {
			return &scan{manifest: manifest{Observed: start.Add(time.Duration(hours) * time.Hour),
				Total: total, Last: 1, Pages: []int32{int32(total)}}, Rows: rows}, nil
		})
	}
	// Match the complete scan to the actual observations written or referenced.
	// The reused IDs must be in ascending order even if the portal reordered ads.
	verify := func(hours int, direct, reused []string) {
		t.Helper()
		var directIDs, reusedIDs []string
		var ordered bool
		err := db.QueryRow(ctx, `
 SELECT ARRAY(SELECT external_id FROM offer_observations WHERE run_id=r.id ORDER BY external_id),
        ARRAY(SELECT o.external_id FROM unnest(m.observation_ids) obs(id)
              JOIN offer_observations o ON o.id=obs.id ORDER BY o.external_id),
        m.run_id IS NULL OR m.observation_ids=ARRAY(SELECT DISTINCT x FROM unnest(m.observation_ids) x ORDER BY x)
 FROM ingestion_runs r LEFT JOIN scan_reused_observations m ON m.run_id=r.id
 WHERE r.status='complete' AND r.observed_at=$1`, start.Add(time.Duration(hours)*time.Hour)).
			Scan(&directIDs, &reusedIDs, &ordered)
		require.NoError(t, err)
		require.Equal(t, direct, directIDs)
		require.Equal(t, reused, reusedIDs)
		require.True(t, ordered)
	}
	a, b, c, d := observation{ID: 1}, observation{ID: 2}, observation{ID: 3}, observation{ID: 4}
	_, err = publish(0, 4, a, b, c, d)
	require.NoError(t, err)
	verify(0, []string{"1", "2", "3", "4"}, []string{})
	price := "50000.00"
	b.Price = &price
	// Fail after the refreshed clocks, events and membership have been written.
	exec(`CREATE FUNCTION refuse_publish() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN RAISE EXCEPTION 'injected failure'; END $$;
 CREATE TRIGGER reject_cursor BEFORE UPDATE ON sources FOR EACH ROW EXECUTE FUNCTION refuse_publish()`)
	_, err = publish(1, 3, c, b, a)
	require.ErrorContains(t, err, "injected failure")
	exec("DROP TRIGGER reject_cursor ON sources")
	var clean bool
	require.NoError(t, db.QueryRow(ctx, `SELECT NOT EXISTS (SELECT FROM scan_reused_observations)
 AND (SELECT count(*)=4 FROM offer_observations) AND (SELECT bool_and(last_seen=$1) FROM offers)`, start).Scan(&clean))
	require.True(t, clean)
	_, err = publish(1, 3, c, b, a)
	require.NoError(t, err)
	verify(1, []string{"2"}, []string{"1", "3"})
	repeat, err := publish(1, 3, c, b, a)
	require.NoError(t, err)
	require.Equal(t, "superseded", repeat.Status)
	_, err = publish(2, 3, a, b, c)
	require.NoError(t, err)
	missed, err := publish(25, 3, c, b, a)
	require.NoError(t, err)
	require.Equal(t, 1, missed.Withdrawn)
	verify(25, []string{}, []string{"1", "2", "3"})
	// Relisted ads and media-only changes get a new immutable observation.
	c.ImageURL = "https://example.test/cover.jpg"
	returned, err := publish(26, 4, d, c, b, a)
	require.NoError(t, err)
	require.Equal(t, 1, returned.Relisted)
	verify(26, []string{"3", "4"}, []string{"1", "2"})
	verify(1, []string{"2"}, []string{"1", "3"})

	_, err = publish(27, 4, a, b, c)
	require.ErrorContains(t, err, "count mismatch")
	_, err = publish(27, 4, a, b, c, a)
	require.ErrorContains(t, err, "incomplete Imot refresh")
	exec("UPDATE ingestion_runs SET observed_at=$1 WHERE observed_at=$2", start.Add(28*time.Hour), start)
	_, err = publish(27, 4, a, b, c, d)
	require.ErrorContains(t, err, "incomplete Imot refresh")
	exec("UPDATE ingestion_runs SET observed_at=$1 WHERE observed_at=$2", start, start.Add(28*time.Hour))
	exec("UPDATE offer_observations SET external_id='wrong' WHERE external_id='1'")
	_, err = publish(27, 4, a, b, c, d)
	require.ErrorContains(t, err, "incomplete Imot refresh")
	require.NoError(t, db.QueryRow(ctx, `SELECT count(*)=4 AND bool_and(r.status='complete')
 FROM scan_reused_observations m JOIN ingestion_runs r ON r.id=m.run_id`).Scan(&clean))
	require.True(t, clean)
	t.Run("full rental catalogue", func(t *testing.T) { checkBulkReuse(t, db, start) })
}

// Exercise the publisher with a full-sized ID array, including a previous miss.
// The small fixture alone cannot expose a per-observation scan of the array.
func checkBulkReuse(t *testing.T, db *pgx.Conn, start time.Time) {
	ctx := t.Context()
	const total = 16837
	rows, hashes := make([]observation, total), make([]string, total)
	for i := range rows {
		rows[i].ID = int64(i + 1)
		data, err := json.Marshal(rows[i])
		require.NoError(t, err)
		hashes[i] = digest(data)
	}
	_, err := db.Exec(ctx, `INSERT INTO sources(source,owner_name,allowed_scope,fetch_policy,parser_version)
 VALUES ($1,'test',$2,'fixture',$3)`, imot.key, imot.search, imot.version)
	require.NoError(t, err)
	_, err = db.Exec(ctx, `WITH prior AS (
 INSERT INTO ingestion_runs(source,scope_hash,mode,parser_version,status,observed_at)
 VALUES ($1,$2,'collect',$3,'complete',$4) RETURNING id
), snapshots AS (
 INSERT INTO offer_observations(run_id,source,external_id,observed_at,canonical_url,fields,content_hash,geo_source,quality)
 SELECT prior.id,$1,seed.n::text,$4,'','{}',seed.hash,'none','unknown'
 FROM prior,unnest($5::text[]) WITH ORDINALITY seed(hash,n)
 RETURNING id,external_id,run_id
)
INSERT INTO offers(source,external_id,first_seen,last_seen,last_changed,last_complete_run,lifecycle,current_observation,missing_count,missing_since)
 SELECT $1,external_id,$4,$4,$4,run_id,'active',id,1,$4 FROM snapshots`,
		imot.key, digest([]byte(imot.search)), imot.version, start, hashes)
	require.NoError(t, err)
	_, err = db.Exec(ctx, `ANALYZE offers; ANALYZE offer_observations; ANALYZE ingestion_runs; SET statement_timeout='20s'`)
	require.NoError(t, err)
	next := start.Add(time.Hour)
	result, err := imot.process(ctx, db, "collect", true, func() (*scan, error) {
		return &scan{manifest: manifest{Observed: next, Total: total, Last: 1, Pages: []int32{total}}, Rows: rows}, nil
	})
	require.NoError(t, err)
	require.Equal(t, "complete", result.Status)
	var exact bool
	require.NoError(t, db.QueryRow(ctx, `
 SELECT cardinality(m.observation_ids)=$2
    AND m.observation_ids=ARRAY(SELECT current_observation FROM offers WHERE source=$1
        AND last_seen=$3 AND last_changed=$4 AND last_complete_run=m.run_id
        AND missing_count=0 AND missing_since IS NULL ORDER BY current_observation)
    AND NOT EXISTS (SELECT FROM offer_observations WHERE run_id=m.run_id)
 FROM scan_reused_observations m JOIN ingestion_runs r ON r.id=m.run_id
 WHERE r.source=$1 AND r.status='complete' AND r.observed_at=$3`, imot.key, total, next, start).Scan(&exact))
	require.True(t, exact)
}
