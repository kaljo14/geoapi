package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// Exercise the actual GET and POST query builders, including the fast path
// for unfiltered event membership. Temp relations shadow the live tables.
func TestAnalyticsParts(t *testing.T) {
	db := os.Getenv("RENTAL_TEST_DATABASE_URL")
	if db == "" {
		t.Skip("set RENTAL_TEST_DATABASE_URL for analytics response parity")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(db)
	require.NoError(t, err)
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	defer pool.Close()
	_, err = pool.Exec(ctx, `
 CREATE TEMP TABLE sources(source text,last_successful_cursor timestamptz);
 CREATE TEMP TABLE ingestion_runs(id int,source text,scope_hash text,started_at timestamptz,ended_at timestamptz,
   observed_at timestamptz,counts jsonb,status text,mode text);
 CREATE TEMP TABLE offers(source text,external_id text,current_observation int,property_group text,missing_count int,
   location geometry(Point,4326),lifecycle text,first_seen timestamptz,last_seen timestamptz,location_rule text);
 CREATE TEMP VIEW located_offers AS SELECT * FROM offers;
 CREATE TEMP TABLE offer_observations(id int,run_id int,source text,external_id text,geo_source text,canonical_url text,fields jsonb);
 CREATE TEMP TABLE scan_reused_observations(run_id int PRIMARY KEY,observation_ids bigint[] NOT NULL);
 CREATE TEMP TABLE offer_events(run_id int,observation_id int,transition text,old_values jsonb,new_values jsonb);
 INSERT INTO sources VALUES ('address_sale','2026-03-29 12:00Z');
 INSERT INTO ingestion_runs
 SELECT id,'address_sale','scope',at,at,at,'{"total":1}','complete','collect'
 FROM (VALUES (1,'2026-03-28 12:00Z'::timestamptz),(2,'2026-03-29 12:00Z')) r(id,at);
 INSERT INTO offers VALUES ('address_sale','11',2,NULL,0,ST_Point(23.32,42.69,4326),'active',
    '2026-03-28 12:00Z','2026-03-29 12:00Z','property-point-v1');
 INSERT INTO offer_observations
 SELECT id,id,'address_sale','11',NULL,NULL,jsonb_build_object('area_sqm',50,'price_eur',price,
   'property_type','Офис','neighborhood','Лозенец')
 FROM (VALUES (1,100000),(2,90000)) p(id,price);
 INSERT INTO offer_events SELECT 1,1,'new',NULL,fields FROM offer_observations WHERE id=1;
 INSERT INTO offer_events SELECT 2,2,'price_changed',a.fields,b.fields FROM offer_observations a,
   offer_observations b WHERE a.id=1 AND b.id=2;`)
	require.NoError(t, err)
	serve := SaleOffers(pool, zap.NewNop())
	for _, filter := range []string{"", "&source=address&type=Office", "&type=Shop", "&location=mapped", "&stars=watch"} {
		read := func(part string) map[string]json.RawMessage {
			t.Helper()
			r := httptest.NewRequest(http.MethodGet, "/api/sale-offers?view=analytics&from=2026-03-27T22:00:00Z&through=2026-03-29T21:00:00Z"+filter+"&part="+part, nil)
			if r.URL.Query().Has("stars") {
				params := map[string]string{}
				for k, v := range r.URL.Query() {
					params[k] = v[0]
				}
				params["stars"] = `["address:11"]`
				body, err := json.Marshal(params)
				require.NoError(t, err)
				r = httptest.NewRequest(http.MethodPost, "/api/sale-offers", strings.NewReader(string(body)))
			}
			w := httptest.NewRecorder()
			serve(w, r)
			require.Equal(t, 200, w.Code, "%s %s: %s", filter, part, w.Body.String())
			require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
			require.Equal(t, "analytics", w.Header().Get("X-Market-View"))
			var got map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
			return got
		}
		full := read("")
		if filter == "" {
			require.JSONEq(t, `[{"day":"2026-03-29","label":"cut","count":1}]`, string(full["daily"]))
			require.JSONEq(t, `[{"portal":"address","reviewed":1,"pinned":1,"active":1}]`, string(full["portal_coverage"]))
		}
		require.Equal(t, map[string]json.RawMessage{"trends": full["trends"], "version": full["version"]}, read("trends"), filter)
		require.Equal(t, map[string]json.RawMessage{"daily": full["daily"], "scan_days": full["scan_days"], "coverage": full["coverage"], "version": full["version"]}, read("comparison"), filter)
		delete(full, "trends")
		require.Equal(t, full, read("overview"), filter)
	}

	// The combined All scans request uses the historical join settings
	// even without a date range or property filter.
	all := httptest.NewRecorder()
	serve(all, httptest.NewRequest(http.MethodGet, "/api/sale-offers?view=analytics", nil))
	require.Equal(t, http.StatusOK, all.Code)
	var report map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(all.Body.Bytes(), &report))
	require.Contains(t, report, "trends")
	require.JSONEq(t, `[{"day":"2026-03-29","label":"cut","count":1}]`, string(report["daily"]))

	// Twelve edits across eleven listings. Neither the repeated cut on ad 11
	// nor the ten-row leaderboard should alter the distinct ad count.
	_, err = pool.Exec(ctx, `
 INSERT INTO ingestion_runs
 SELECT 3,source,scope_hash,observed_at+interval '2 hours',observed_at+interval '3 hours',
        observed_at+interval '2 hours','{"total":11}',status,mode FROM ingestion_runs WHERE id=2;
 INSERT INTO offer_observations
 SELECT i,3,'address_sale',i::text,NULL,NULL,
    jsonb_build_object('area_sqm',50,'price_eur',80000,'property_type','Офис','neighborhood','Лозенец')
 FROM generate_series(11,21) i;
 INSERT INTO offers
 SELECT 'address_sale',i::text,i,NULL,0,NULL,'active',r.observed_at,r.observed_at,NULL
 FROM generate_series(12,21) i CROSS JOIN ingestion_runs r WHERE r.id=3;
 UPDATE offers SET current_observation=11 WHERE external_id='11';
 INSERT INTO offer_events SELECT 3,b.id,'price_changed',a.fields,b.fields FROM offer_observations a,
   offer_observations b WHERE a.id=2 AND b.run_id=3;`)
	require.NoError(t, err)
	for _, tt := range []struct{ query, ads string }{
		{"", "11"},
		{"&type=Shop", "0"},
		{"&from=2026-03-30T00:00:00Z", "null"},
		{"&through=2026-03-29T00:00:00Z", "null"},
	} {
		w := httptest.NewRecorder()
		serve(w, httptest.NewRequest(http.MethodGet, "/api/sale-offers?view=analytics&part=overview&source=address"+tt.query, nil))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var got map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		require.Equal(t, tt.ads, string(got["reduced_listings"]), tt.query)
		if tt.query == "" {
			require.JSONEq(t, `[{"day":"2026-03-29","label":"cut","count":12}]`, string(got["daily"]))
			var top []struct{ Edits int }
			require.NoError(t, json.Unmarshal(got["reductions"], &top))
			require.Len(t, top, 10)
			require.Equal(t, 2, top[0].Edits)
		}
	}
}
