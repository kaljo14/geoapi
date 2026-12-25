package metro

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSurfacePublication(t *testing.T) {
	db := publicationDB(t)
	ctx := t.Context()
	migration := func(direction string) {
		t.Helper()
		sql, err := os.ReadFile("../../migrations/000066_surface_service." + direction + ".sql")
		require.NoError(t, err)
		_, err = db.Exec(ctx, string(sql))
		require.NoError(t, err)
	}
	migration("up")
	defer migration("down")
	handler := SurfaceHandler(db)
	fetch := func(encoding, etag string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/metro/surface", nil)
		req.Header.Set("Accept-Encoding", encoding)
		req.Header.Set("If-None-Match", etag)
		w := httptest.NewRecorder()
		handler(w, req)
		return w
	}
	require.Equal(t, 503, fetch("", "").Code)
	require.Error(t, PublishSurface(ctx, db, SurfaceFeed{}))
	path := os.Getenv("SOFIA_GTFS_ZIP")
	if path == "" {
		t.Skip("set SOFIA_GTFS_ZIP for the full import")
	}
	s, err := StageSurface(ctx, path, time.Date(2026, 12, 24, 7, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.NoError(t, PublishSurface(ctx, db, s))
	require.NoError(t, PublishSurface(ctx, db, s))
	var n int
	require.NoError(t, db.QueryRow(ctx, `SELECT count(*) FROM surface_stops`).Scan(&n))
	require.Equal(t, 3148, n)
	w := fetch("gzip, deflate", "")
	require.Equal(t, 200, w.Code)
	require.Equal(t, "gzip", w.Header().Get("Content-Encoding"))
	gz, err := gzip.NewReader(w.Body)
	require.NoError(t, err)
	var data SurfaceFeed
	require.NoError(t, json.NewDecoder(gz).Decode(&data))
	require.NoError(t, gz.Close())
	require.Equal(t, "2026-12-24", data.ServiceDate)
	require.Len(t, data.Stops, 3148)
	require.Equal(t, data.SHA256, s.SHA256)
	require.Equal(t, 304, fetch("", w.Header().Get("ETag")).Code)
	require.Equal(t, "", fetch("gzip;q=0", "").Header().Get("Content-Encoding"))
	s.SHA256 = strings.Repeat("a", 64)
	s.Retrieved = s.Retrieved.Add(-time.Hour)
	require.Error(t, PublishSurface(ctx, db, s))
	s.Retrieved = s.Retrieved.Add(2 * time.Hour)
	require.NoError(t, PublishSurface(ctx, db, s))
	require.NotEqual(t, w.Header().Get("ETag"), fetch("", "").Header().Get("ETag"))
	require.NoError(t, RollbackSurface(ctx, db))
	require.Error(t, PublishSurface(ctx, db, s))
	require.Equal(t, w.Header().Get("ETag"), fetch("", "").Header().Get("ETag"))
}

func TestRefreshLockAndClock(t *testing.T) {
	now := time.Date(2026, 12, 24, 0, 13, 0, 0, time.FixedZone("Sofia", 7200))
	require.Equal(t, time.Hour, nextRefresh(now))
	require.Equal(t, time.Minute, nextRefresh(now.Add(-time.Minute)))
	require.Equal(t, 59*time.Minute, nextRefresh(now.Add(time.Minute)))
	db := publicationDB(t)
	first, err := claimRefresh(t.Context(), db)
	require.NoError(t, err)
	require.NotNil(t, first)
	other, err := claimRefresh(t.Context(), db)
	releaseRefresh(first)
	require.NoError(t, err)
	require.Nil(t, other)
	again, err := claimRefresh(t.Context(), db)
	require.NoError(t, err)
	require.NotNil(t, again)
	releaseRefresh(again)
}

func TestSurfaceUpgradeDuringCollectors(t *testing.T) {
	ctx := t.Context()
	pool := publicationDB(t)
	db, err := pool.Acquire(ctx)
	require.NoError(t, err)
	defer db.Release()
	exec := func(sql string) {
		t.Helper()
		_, err := db.Exec(ctx, sql)
		require.NoError(t, err)
	}
	for _, name := range []string{"000045_offer_ingestion", "000063_metro_snapshots", "000066_surface_service"} {
		sql, err := os.ReadFile("../../migrations/" + name + ".up.sql")
		require.NoError(t, err)
		exec(string(sql))
		if name == "000063_metro_snapshots" {
			exec(`INSERT INTO metro_snapshots(service_date,retrieved_at,feed_version,sha256)
			  VALUES((now() AT TIME ZONE 'Europe/Sofia')::date,now(),'existing',repeat('0',64));
			  UPDATE metro_publication SET active=1;`)
		}
	}
	metroDue, surfaceDue, err := refreshDue(ctx, db)
	require.NoError(t, err)
	require.False(t, metroDue)
	require.True(t, surfaceDue)
	exec(`INSERT INTO ingestion_runs(source,scope_hash,mode,parser_version,status)
	 SELECT 'address',s::text,'collect','1','running' FROM generate_series(1,2) s`)
	_, _, err = refreshDue(ctx, db)
	require.ErrorIs(t, err, errCollectorsBusy)
	exec("UPDATE surface_publication SET paused=true")
	metroDue, surfaceDue, err = refreshDue(ctx, db)
	require.NoError(t, err)
	require.False(t, metroDue || surfaceDue)
	exec(`UPDATE ingestion_runs SET started_at=now()-interval '2 hours' WHERE scope_hash='1';
	UPDATE surface_publication SET paused=false;
	UPDATE metro_snapshots SET service_date=service_date-1`)
	metroDue, surfaceDue, err = refreshDue(ctx, db)
	require.NoError(t, err)
	require.True(t, metroDue && surfaceDue)
}

func TestSurfaceDecodeLimit(t *testing.T) {
	var buf bytes.Buffer
	writer := gzip.NewWriter(&buf)
	input := strings.Repeat("X", 8192)
	_, err := writer.Write([]byte(input))
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	raw, err := decodeSurface(buf.Bytes(), 8192)
	require.NoError(t, err)
	require.Equal(t, input, string(raw))
	raw, err = decodeSurface(buf.Bytes(), 8191)
	require.ErrorContains(t, err, "exceeds")
	require.Nil(t, raw)
	_, err = decodeSurface(buf.Bytes()[:buf.Len()-1], 8192)
	require.Error(t, err)
	_, err = decodeSurface(append(buf.Bytes(), buf.Bytes()...), 8192)
	require.ErrorContains(t, err, "exceeds")
}
