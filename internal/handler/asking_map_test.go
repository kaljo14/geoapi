package handler

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestAskingSchedule(t *testing.T) {
	for _, tc := range []struct {
		now, source, expect string
		sale                bool
	}{
		{"2026-03-30T06:59:59Z", "imot", "2026-03-27T13:00:00Z", false},
		{"2026-03-30T07:00:00Z", "imot", "2026-03-30T06:00:00Z", false},
		{"2026-10-25T18:00:00Z", "address", "2026-10-23T12:00:00Z", false},
		{"2026-12-24T11:30:00Z", "address_sale", "2026-12-24T09:20:00Z", true},
		{"2026-12-24T11:30:00Z", "imot_sale", "2026-12-24T08:20:00Z", true},
		{"2026-12-24T12:20:00Z", "imot_sale", "2026-12-24T11:20:00Z", true},
	} {
		now, err := time.Parse(time.RFC3339, tc.now)
		require.NoError(t, err)
		due, err := askingDue(now, tc.sale)
		require.NoError(t, err)
		require.Equal(t, tc.expect, due[tc.source].Format(time.RFC3339))
		require.NotContains(t, due, "imoti")
	}
}

func TestAskingMapRejectsMixedFilters(t *testing.T) {
	for _, query := range []string{"", "type=Shop", "type=Other&vat=excluded", "vat=unknown&type=Shop&region=oblast", "vat=unknown&type=Shop&type=Studio", "vat=unknown&type=Shop&location=mapped"} {
		w := httptest.NewRecorder()
		SaleOffers(nil, zap.NewNop())(w, httptest.NewRequest("GET", "/api/sale-offers?view=asking-map&"+query, nil))
		require.Equal(t, 400, w.Code, query)
	}
}

func TestAskingMapAcceptsAllTypes(t *testing.T) {
	params := url.Values{"view": {"asking-map"}, "vat": {"unknown"}}
	require.True(t, validAskingMap(params))
	params.Set("type", "")
	require.True(t, validAskingMap(params))
}

func askingPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	db := os.Getenv("RENTAL_TEST_DATABASE_URL")
	if db == "" {
		t.Skip("set RENTAL_TEST_DATABASE_URL for PostGIS asking map tests")
	}
	cfg, err := pgxpool.ParseConfig(db)
	require.NoError(t, err)
	cfg.MaxConns = 1
	p, err := pgxpool.NewWithConfig(t.Context(), cfg)
	require.NoError(t, err)
	t.Cleanup(p.Close)
	return p
}

type testRate struct {
	Name              string
	N, Unpinned       int
	Median, Low, High *float64
	Members, Portals  []string
}

func TestAskingMapSample(t *testing.T) {
	pool := askingPool(t)
	ctx := t.Context()
	_, err := pool.Exec(ctx, `
 CREATE TEMP TABLE listing_location_reviews(id int);
 CREATE TEMP TABLE listing_location_releases(rule text);
 CREATE TEMP TABLE listing_location_evidence(id int);
 CREATE TEMP TABLE cadastre_current(dataset_id text);
 CREATE TEMP TABLE sources(source text,last_successful_cursor timestamptz);
 CREATE TEMP TABLE ingestion_runs(source text,observed_at timestamptz,status text,mode text);
 CREATE TEMP TABLE offers(source text,external_id text,current_observation int, property_group text,missing_count int,
    lifecycle text, location geometry(Point,4326), first_seen timestamptz,last_seen timestamptz,location_rule text);
 CREATE TEMP VIEW located_offers AS SELECT * FROM offers;
 CREATE TEMP TABLE offer_observations(id int PRIMARY KEY,fields jsonb,geo_source text,canonical_url text);
 INSERT INTO sources VALUES ('address',now()),('home2u',now()-interval '30 days'), ('imot',now());
 INSERT INTO ingestion_runs SELECT source,last_successful_cursor,'complete','collect' FROM sources;
 INSERT INTO offers SELECT CASE i WHEN 11 THEN 'imot' WHEN 12 THEN 'home2u' ELSE 'address' END, i::text,i,
    CASE WHEN i IN(1,11) THEN 'A' END,CASE WHEN i IN (10,13) THEN 1 ELSE 0 END,
    CASE WHEN i=14 THEN 'withdrawn' ELSE 'active' END,CASE WHEN i=1 THEN ST_Point(23,42,4326) END,
    now(),CASE WHEN i=12 THEN now()-interval '30 days' ELSE now() END,NULL FROM generate_series(1,22) i;
 INSERT INTO offer_observations SELECT i,jsonb_strip_nulls(jsonb_build_object(
   'currency',CASE WHEN i=15 THEN 'USD' ELSE 'EUR' END,'price_eur',i*100,
   'area_sqm',CASE WHEN i=16 THEN 0 ELSE 100 END, 'property_type',CASE WHEN i=17 THEN 'Office' ELSE 'Магазин' END,
   'price_from',i=18, 'vat',CASE WHEN i=19 THEN 'included' ELSE 'unknown' END,
   'area_max_sqm',CASE WHEN i=20 THEN 500 END,'transaction','rent','period',CASE WHEN i=21 THEN 'year' ELSE 'month' END,
   'neighborhood',CASE WHEN i=22 THEN 'Mladost 1' WHEN i=4 THEN 'Lozenets' ELSE 'Лозенец' END)),
   NULL,NULL FROM generate_series(1,22) i;
 `)
	require.NoError(t, err)
	query := url.Values{"view": {"asking-map"}, "type": {"Shop"}, "vat": {"unknown"}}
	var cache askingMapCache
	load := func() (string, []testRate) {
		t.Helper()
		snap, err := cache.load(ctx, pool, query, false, time.Now())
		require.NoError(t, err)
		var rows []testRate
		require.NoError(t, json.Unmarshal(snap.Districts, &rows))
		require.Len(t, rows, 2)
		require.Equal(t, "Лозенец", rows[0].Name)
		require.Equal(t, "Младост 1", rows[1].Name)
		require.Equal(t, []string{"address"}, rows[0].Portals)
		require.Equal(t, []string{"address:22"}, rows[1].Members)
		// Monitor and map must agree even with overdue or missing sources.
		args, err := marketParams(url.Values{"view": {"analytics"}, "type": {"Shop"}, "vat": {"unknown"}}, false)
		require.NoError(t, err)
		var rates []byte
		err = pool.QueryRow(ctx, analyticsBase+askingClocks+marketListingStats+currentStats+
			" SELECT to_jsonb(d) FROM (SELECT "+currentRates+" FROM active_stats WHERE neighborhood='Лозенец') d", args).Scan(&rates)
		require.NoError(t, err)
		var monitor testRate
		require.NoError(t, json.Unmarshal(rates, &monitor))
		require.Equal(t, rows[0].N, monitor.N)
		require.Equal(t, rows[0].Median, monitor.Median)
		require.Equal(t, rows[0].Low, monitor.Low)
		require.Equal(t, rows[0].High, monitor.High)
		return snap.Version, rows
	}
	// The initial portal point is far outside Lozenets. It cannot count as
	// mapped or displace its grouped winner. A correction invalidates the
	// cache and changes only the unpinned count.
	initial, bad := load()
	require.Equal(t, 9, bad[0].Unpinned)
	_, err = pool.Exec(ctx, "UPDATE offers SET location=ST_Point(23.325,42.673,4326) WHERE external_id='1'")
	require.NoError(t, err)
	v, rows := load()
	require.NotEqual(t, initial, v)
	require.Equal(t, bad[0].Members, rows[0].Members)
	require.Equal(t, 9, rows[0].N)
	require.Equal(t, 8, rows[0].Unpinned)
	require.Nil(t, rows[0].Median)
	require.Nil(t, rows[0].Low)
	require.Nil(t, rows[0].High)
	_, err = pool.Exec(ctx, "UPDATE offers SET missing_count=0 WHERE external_id='10'")
	require.NoError(t, err)
	latest, rows := load()
	require.NotEqual(t, v, latest)
	require.Equal(t, 10, rows[0].N)
	require.Len(t, rows[0].Members, 10)
	require.Equal(t, 5.5, *rows[0].Median)
	require.Equal(t, 3.25, *rows[0].Low)
	require.Equal(t, 7.75, *rows[0].High)
	same, _ := load()
	require.Equal(t, latest, same)
	w := httptest.NewRecorder()
	RentalOffers(pool, zap.NewNop(), false)(w, httptest.NewRequest("GET", "/api/rental-offers?"+query.Encode(), nil))
	require.Equal(t, 200, w.Code)
	require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	require.Equal(t, "asking-map", w.Header().Get("X-Market-View"))
	var response askingSnapshot
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	require.Equal(t, latest, response.Version)

	all := url.Values{"view": {"asking-map"}, "vat": {"unknown"}}
	w = httptest.NewRecorder()
	RentalOffers(pool, zap.NewNop(), false)(w, httptest.NewRequest("GET", "/api/rental-offers?"+all.Encode(), nil))
	require.Equal(t, 200, w.Code, w.Body.String())
	var combined askingSnapshot
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &combined))
	require.NotEqual(t, latest, combined.Version)
	var combinedRows []testRate
	require.NoError(t, json.Unmarshal(combined.Districts, &combinedRows))
	require.Len(t, combinedRows, 2)
	require.Equal(t, "Лозенец", combinedRows[0].Name)
	require.Equal(t, 11, combinedRows[0].N)
	require.NotNil(t, combinedRows[0].Median)
	require.Equal(t, 6.0, *combinedRows[0].Median)
	require.Contains(t, combinedRows[0].Members, "address:17")
	require.NotContains(t, combinedRows[0].Members, "address:19")

	_, err = pool.Exec(ctx, `UPDATE offer_observations SET fields=fields||'{"neighborhood":"Sofia"}' WHERE id=2`)
	require.NoError(t, err)
	corrected, rows := load()
	require.NotEqual(t, latest, corrected)
	require.Equal(t, 9, rows[0].N)
	require.Nil(t, rows[0].Median)
	snap, err := cache.load(ctx, pool, query, false, time.Now().Add(14*24*time.Hour))
	require.NoError(t, err)
	require.JSONEq(t, "[]", string(snap.Districts))
}

func TestAskingMapProfile(t *testing.T) {
	timestamp := os.Getenv("ASKING_MAP_PROFILE_AT")
	if timestamp == "" {
		t.Skip("provide ASKING_MAP_PROFILE_AT on a disposable snapshot")
	}
	now, err := time.Parse(time.RFC3339, timestamp)
	require.NoError(t, err)
	pool := askingPool(t)
	for _, sale := range []bool{false, true} {
		var cache askingMapCache
		for i := 0; i < 2; i++ {
			started := time.Now()
			snap, err := cache.load(t.Context(), pool, url.Values{"view": {"asking-map"}, "type": {"1-bedroom apartment"}, "vat": {"unknown"}}, sale, now)
			require.NoError(t, err)
			var rows []testRate
			require.NoError(t, json.Unmarshal(snap.Districts, &rows))
			var samples, unpinned, eligible int
			for _, r := range rows {
				if r.N >= 10 {
					eligible++
				}
				require.Len(t, r.Members, r.N)
				samples += r.N
				unpinned += r.Unpinned
			}
			t.Logf("sale=%v read=%d sample=%d unpinned=%d areas=%d enough=%d bytes=%d elapsed=%v", sale, i, samples, unpinned, len(rows), eligible, len(snap.Districts), time.Since(started))
		}
	}
}
