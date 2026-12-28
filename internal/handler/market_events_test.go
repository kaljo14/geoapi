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
	"go.uber.org/zap"
)

func TestFilteredMarketEvents(t *testing.T) {
	db := os.Getenv("RENTAL_TEST_DATABASE_URL")
	if db == "" {
		t.Skip("set RENTAL_TEST_DATABASE_URL for market event coverage")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(db)
	require.NoError(t, err)
	cfg.MaxConns = 1 // Keep the temporary relations visible to the handler.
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
 CREATE TEMP TABLE offer_observations(id int PRIMARY KEY,source text,external_id text,geo_source text,canonical_url text,fields jsonb);
 CREATE TEMP TABLE offer_galleries(source text,external_id text,canonical_url text,image_urls jsonb,image_prefix text);
 CREATE TEMP TABLE offer_events(id int,run_id int,observation_id int,transition text,old_values jsonb,new_values jsonb);
 INSERT INTO sources VALUES ('address_sale','2026-03-30 12:00Z'),('imot_sale','2026-03-29 12:00Z');
 INSERT INTO ingestion_runs
 SELECT id,source,scope,at,at+interval '1 hour',at,'{}',status,'collect'
 FROM (VALUES (1,'address_sale','a','2026-03-28 12:00Z'::timestamptz,'complete'),
   (2,'address_sale','a','2026-03-29 12:00Z','complete'),
   (3,'imot_sale','i','2026-03-29 12:00Z','complete'),
   (4,'address_sale','b','2026-03-30 12:00Z','complete'),
   (5,'address_sale','b','2026-03-31 12:00Z','failed')) r(id,source,scope,at,status);
 INSERT INTO offers VALUES
   ('address_sale','11',2,NULL,0,NULL,'active','2026-03-28 12:00Z','2026-03-29 12:00Z',NULL),
   ('address_sale','12',3,NULL,3,NULL,'withdrawn','2026-03-28 12:00Z','2026-03-28 12:00Z',NULL);
 INSERT INTO offer_observations
 SELECT id,'address_sale',offer,NULL,NULL,jsonb_build_object('area_sqm',75,'price_eur',price,
   'property_type','Тристаен апартамент','neighborhood','Лозенец')
 FROM (VALUES (1,'11',200000),(2,'11',300000),(3,'12',250000)) p(id,offer,price);
 INSERT INTO offer_events SELECT 1,1,1,'new',NULL,fields FROM offer_observations WHERE id=1;
 INSERT INTO offer_events SELECT 2,2,2,'price_changed',a.fields,b.fields FROM offer_observations a,
   offer_observations b WHERE a.id=1 AND b.id=2;
 INSERT INTO offer_events SELECT 3,2,3,'withdrawn',fields,NULL FROM offer_observations WHERE id=3;`)
	require.NoError(t, err)
	serve := SaleOffers(pool, zap.NewNop())
	read := func(view, filter string) map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		serve(w, httptest.NewRequest(http.MethodGet, "/api/sale-offers?view="+view+filter, nil))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var got map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		return got
	}
	const district = "&type=2-bedroom+apartment&district=Лозенец"
	const recent = "&from=2026-03-29T00:00:00Z"
	// The modern inventory and legacy map projection should agree, even
	// after a price change and a later scan that missed this ad.
	for _, view := range []string{"inventory", "unplaced"} {
		page := read(view, "")
		require.Len(t, page["offers"], 1)
		card := page["offers"].([]any)[0].(map[string]any)
		for field, day := range map[string]int{"first_seen": 28, "scraped_at": 29} {
			stamp, _ := card[field].(string)
			at, err := time.Parse(time.RFC3339, stamp)
			require.NoError(t, err)
			require.Equal(t, time.Date(2026, 3, day, 12, 0, 0, 0, time.UTC), at.UTC(), "%s %s", view, field)
		}
	}
	for _, view := range []string{"summary", "activity"} {
		// An old ask matched the budget. The current listing no longer does.
		for _, window := range []string{"", recent} {
			empty := read(view, district+"&max=225000"+window)
			require.Empty(t, empty["offers"])
			require.Empty(t, empty["events"])
			require.Equal(t, true, empty["covered"])
			require.Equal(t, false, empty["baseline_only"])
			if view == "summary" {
				require.EqualValues(t, 0, empty["active"])
				require.EqualValues(t, 0, empty["unplaced"])
				require.Empty(t, empty["counts"])
			}
		}
		// Zero active inventory does not imply zero matching events.
		gone := read(view, district+"&max=250000"+recent)
		require.Len(t, gone["offers"], 1)
		require.Len(t, gone["events"], 1)
		require.Equal(t, "withdrawn", gone["events"].([]any)[0].(map[string]any)["kind"])
		if view == "summary" {
			require.EqualValues(t, 0, gone["active"])
			require.EqualValues(t, 1, gone["counts"].(map[string]any)["withdrawn"])
		}
		for _, tc := range []struct {
			filter                string
			covered, baselineOnly bool
		}{
			{"&through=2026-03-29T00:00:00Z", true, true},
			{recent + "&source=imot", true, true},
			{recent + "&through=2026-03-30T00:00:00Z", true, false},
			{"&published_from=2026-03-30T12:30:00Z", true, true}, // new scope
			{"&from=2026-03-31T00:00:00Z", false, false},         // failed scan
		} {
			got := read(view, tc.filter)
			require.Equal(t, tc.covered, got["covered"], tc.filter)
			require.Equal(t, tc.baselineOnly, got["baseline_only"], tc.filter)
		}
	}
	all := read("summary", district+"&max=300000")
	require.EqualValues(t, 1, all["active"])
	require.EqualValues(t, 1, all["unplaced"])
	require.Len(t, all["events"], 2)
	require.NotContains(t, all["counts"], "new")
}
