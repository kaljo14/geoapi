package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zaptest"
)

// Only the selected scan's explicit members belong in its snapshot. The
// original observation may predate the range or occur on a different Sofia day.
func TestReusedMarketObservations(t *testing.T) {
	db := os.Getenv("RENTAL_TEST_DATABASE_URL")
	if db == "" {
		t.Skip("set RENTAL_TEST_DATABASE_URL for historical scan membership")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(db)
	require.NoError(t, err)
	cfg.MaxConns = 1 // The handler must see this connection's temporary tables.
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	defer pool.Close()
	_, err = pool.Exec(ctx, `
 CREATE TEMP TABLE sources(source text,last_successful_cursor timestamptz);
 CREATE TEMP TABLE ingestion_runs(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),label text UNIQUE,source text,
   scope_hash text DEFAULT 'city',observed_at timestamptz,started_at timestamptz DEFAULT now(),
   counts jsonb,status text DEFAULT 'complete',mode text DEFAULT 'collect');
 CREATE TEMP TABLE offer_observations(id bigint PRIMARY KEY,run_id uuid REFERENCES ingestion_runs(id),
   source text,external_id text,fields jsonb);
 CREATE TEMP TABLE scan_reused_observations(run_id uuid PRIMARY KEY REFERENCES ingestion_runs(id),observation_ids bigint[] NOT NULL);
 CREATE TEMP TABLE offer_events(run_id uuid,observation_id bigint,transition text,old_values jsonb,new_values jsonb);

 INSERT INTO ingestion_runs(label,source,observed_at,counts) VALUES
   ('seed','imot','2026-03-27 21:59Z','{"total":3}'),
   ('first','imot','2026-03-27 22:00Z','{"total":2}'),
   ('early','imot','2026-03-28 22:00Z','{"total":2}'),
   ('mixed','imot','2026-03-29 20:54Z','{"total":2}'),
   ('failed','imot','2026-03-29 20:55Z','{"total":2}'),
   ('replay','imot','2026-03-29 20:56Z','{"total":2}'),
   ('last','imot','2026-03-29 21:00Z','{"total":2}'),
   ('other','imot_sale','2026-03-27 21:59Z','{"total":1}');
 UPDATE ingestion_runs SET status='failed' WHERE label='failed';
 UPDATE ingestion_runs SET mode='replay' WHERE label='replay';
 INSERT INTO ingestion_runs(label,source,observed_at,counts)
 SELECT s,s,CASE s WHEN 'address' THEN '2026-03-29 20:51Z'::timestamptz ELSE '2026-03-29 20:58Z' END,
   '{"total":1}' FROM unnest(ARRAY['address','bgproperties','home2u','imoti']) s;
 INSERT INTO sources SELECT source,max(observed_at) FROM ingestion_runs GROUP BY source;

 INSERT INTO offer_observations
 SELECT o.id,r.id,r.source,o.ad,jsonb_build_object('price_eur',o.price,'area_sqm',100,'currency','EUR',
   'vat',o.vat,'property_type','Магазин','neighborhood','Лозенец')
 FROM (VALUES
   (11,'seed','1',1000,'excluded'),(12,'seed','2',2000,'included'),(13,'seed','3',8000,'included'),
   (21,'mixed','1',900,'excluded'),(31,'other','2',200000,'included'),
   (41,'address','2',1100,'unknown'),(42,'bgproperties','1',1200,'unknown'),
   (43,'home2u','1',1300,'unknown'),(44,'imoti','1',1400,'unknown')
 ) o(id,label,ad,price,vat) JOIN ingestion_runs r USING(label);
 INSERT INTO scan_reused_observations
 SELECT id,CASE label WHEN 'mixed' THEN ARRAY[12] WHEN 'last' THEN ARRAY[21,12] ELSE ARRAY[11,12] END
 FROM ingestion_runs WHERE label IN ('first','early','mixed','last');
 INSERT INTO offer_events
 SELECT b.run_id,b.id,'price_changed',a.fields,b.fields FROM offer_observations a,offer_observations b
 WHERE a.id=11 AND b.id=21;`)
	require.NoError(t, err)
	serve := RentalOffers(pool, zaptest.NewLogger(t), false)
	const start = "&from=2026-03-27T22:00:00Z"
	const twoDays = start + "&through=2026-03-29T21:00:00Z"
	const threeDays = start + "&through=2026-03-30T21:00:00Z"
	read := func(t *testing.T, view, query string) []map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		serve(w, httptest.NewRequest(http.MethodGet, "/api/rental-offers?view="+view+query, nil))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.Equal(t, view, w.Header().Get("X-Market-View"))
		var got struct{ History, Trends []map[string]any }
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		if view == "analytics-history" {
			return got.History
		}
		return got.Trends
	}
	history := func(t *testing.T, query string) []map[string]any {
		t.Helper()
		return read(t, "analytics-history", query)
	}
	trend := func(t *testing.T, query string) map[string]any {
		t.Helper()
		rows := read(t, "analytics", "&part=trends&source=imot"+query)
		require.Len(t, rows, 1)
		return rows[0]
	}
	checkDay := func(t *testing.T, row map[string]any, day, stamp string, active, reused int, median float64) {
		t.Helper()
		require.Nil(t, row["gap"])
		require.Equal(t, day, row["day"])
		require.EqualValues(t, active, row["active"])
		require.EqualValues(t, reused, row["reused"])
		require.EqualValues(t, active, row["n"])
		require.Equal(t, median, row["median"])
		timestamp, ok := row["observed_at"].(string)
		require.True(t, ok, "expected scan timestamp, got %v", row["observed_at"])
		observed, err := time.Parse(time.RFC3339, timestamp)
		require.NoError(t, err)
		require.Equal(t, stamp, observed.UTC().Format(time.RFC3339))
	}
	checkGap := func(t *testing.T, row map[string]any, gap string) {
		t.Helper()
		require.Equal(t, gap, row["gap"])
		require.EqualValues(t, 0, row["n"])
		for _, field := range []string{"active", "median", "low", "high", "reused", "observed_at"} {
			require.Contains(t, row, field)
			require.Nil(t, row[field], field)
		}
	}

	t.Run("Sofia midnight and latest completed collection", func(t *testing.T) {
		rows := history(t, twoDays+"&source=imot")
		require.Len(t, rows, 2)
		checkDay(t, rows[0], "2026-03-28", "2026-03-27T22:00:00Z", 2, 2, 15)
		checkDay(t, rows[1], "2026-03-29", "2026-03-29T20:54:00Z", 2, 1, 14.5)
		rows = history(t, threeDays+"&source=imot")
		require.Len(t, rows, 3)
		checkDay(t, rows[2], "2026-03-30", "2026-03-29T21:00:00Z", 2, 2, 14.5)
	})

	t.Run("filter after validating membership", func(t *testing.T) {
		const filters = twoDays + "&source=imot&type=Shop&district=Лозенец&max_area=100"
		rows := history(t, filters+"&vat=included&min_rate=20")
		require.Len(t, rows, 2)
		checkDay(t, rows[1], "2026-03-29", "2026-03-29T20:54:00Z", 1, 1, 20)
		rows = history(t, filters+"&vat=excluded&max=900")
		require.Len(t, rows, 2)
		require.EqualValues(t, 0, rows[0]["active"])
		require.EqualValues(t, 0, rows[0]["reused"])
		require.Nil(t, rows[0]["gap"])
		require.Nil(t, rows[0]["median"])
		checkDay(t, rows[1], "2026-03-29", "2026-03-29T20:54:00Z", 1, 0, 9)
	})

	t.Run("pool of new and reused rows", func(t *testing.T) {
		rows := history(t, twoDays+"&pool=1")
		require.Len(t, rows, 2)
		checkGap(t, rows[0], "missing")
		require.Equal(t, "all", rows[1]["source"])
		checkDay(t, rows[1], "2026-03-29", "2026-03-29T20:58:00Z", 6, 1, 12.5)
	})

	t.Run("unchanged ads contribute to the matched denominator", func(t *testing.T) {
		for _, window := range []string{twoDays, threeDays} {
			for _, tc := range []struct {
				filter            string
				sample, cuts, net int
			}{
				{"", 2, 1, -5}, {"&vat=included", 1, 0, 0}, {"&vat=excluded", 1, 1, -10},
			} {
				row := trend(t, window+tc.filter)
				require.Nil(t, row["gap"])
				require.Equal(t, []any{map[string]any{"district": "Лозенец", "sample": float64(tc.sample),
					"cuts": float64(tc.cuts), "rises": float64(0), "median_net": float64(tc.net)}}, row["districts"])
			}
			// The €900 ask matched only at the end of the window.
			require.Empty(t, trend(t, window+"&max=900")["districts"])
		}
	})

	const mixedID = "(SELECT id FROM ingestion_runs WHERE label='mixed')"
	const firstID = "(SELECT id FROM ingestion_runs WHERE label='first')"
	const corrupt = "UPDATE scan_reused_observations SET observation_ids="
	for _, tc := range []struct {
		name, mutation string
		dayIndex       int
	}{
		{"legacy sparse", "DELETE FROM scan_reused_observations WHERE run_id=" + mixedID, 1},
		{"wrong count", `UPDATE ingestion_runs SET counts='{"total":3}' WHERE label='mixed'`, 1},
		{"missing observation", corrupt + "ARRAY[999] WHERE run_id=" + mixedID, 1},
		{"other market", corrupt + "ARRAY[31] WHERE run_id=" + mixedID, 1},
		{"other portal", corrupt + "ARRAY[41] WHERE run_id=" + mixedID, 1},
		{"duplicate reuse", corrupt + "ARRAY[11,11] WHERE run_id=" + firstID, 0},
		// The current and reused rows have different observation IDs but both refer to ad 1.
		{"old and current versions of one ad", corrupt + "ARRAY[11] WHERE run_id=" + mixedID, 1},
		// Even when the two valid members match total, a dangling extra ID is corruption.
		{"unresolved extra member", corrupt + "ARRAY[12,999] WHERE run_id=" + mixedID, 1},
		{"failed origin", "UPDATE ingestion_runs SET status='failed' WHERE label='seed'", 0},
		{"future origin", corrupt + "ARRAY[21,12] WHERE run_id=" + firstID, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := pool.Exec(ctx, tc.mutation)
			require.NoError(t, err)
			t.Cleanup(func() {
				_, err := pool.Exec(ctx, `
 UPDATE ingestion_runs SET status='complete' WHERE label='seed';
 UPDATE ingestion_runs SET counts='{"total":2}' WHERE label='mixed';
 INSERT INTO scan_reused_observations
 SELECT id,CASE label WHEN 'mixed' THEN ARRAY[12] ELSE ARRAY[11,12] END FROM ingestion_runs WHERE label IN ('first','mixed')
 ON CONFLICT(run_id) DO UPDATE SET observation_ids=excluded.observation_ids;`)
				require.NoError(t, err)
			})
			// Invalid members outside the VAT filter still invalidate the whole snapshot.
			rows := history(t, twoDays+"&source=imot&vat=excluded")
			require.Len(t, rows, 2)
			checkGap(t, rows[tc.dayIndex], "sparse")
			row := trend(t, twoDays+"&vat=excluded")
			require.Equal(t, "sparse", row["gap"])
			require.Empty(t, row["districts"])
		})
	}
}
