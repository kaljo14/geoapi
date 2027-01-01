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

func TestDetailAsking(t *testing.T) {
	db := os.Getenv("RENTAL_TEST_DATABASE_URL")
	if db == "" {
		t.Skip("set RENTAL_TEST_DATABASE_URL for listing asking periods")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(db)
	require.NoError(t, err)
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	defer pool.Close()
	exec := func(stmt string, args ...any) {
		t.Helper()
		_, err := pool.Exec(ctx, stmt, args...)
		require.NoError(t, err)
	}
	// 121 changes of observed state, then one unchanged scan reusing the
	// latest observation. A rental with the same external ID has older data.
	exec(`
 CREATE TEMP TABLE ingestion_runs(id int PRIMARY KEY,source text,scope_hash text DEFAULT 'city',
   observed_at timestamptz,status text DEFAULT 'complete',mode text DEFAULT 'collect');
 CREATE TEMP TABLE offers(source text,external_id text,current_observation int,property_group uuid,missing_count int,
   location geometry(Point,4326),lifecycle text,first_seen timestamptz,last_seen timestamptz,location_rule text);
 CREATE TEMP VIEW located_offers AS SELECT * FROM offers;
 CREATE TEMP TABLE offer_observations(id int PRIMARY KEY,run_id int,source text,external_id text,
   observed_at timestamptz,geo_source text,canonical_url text,fields jsonb);
 CREATE TEMP TABLE current_commercial_evidence(source text,external_id text,detail jsonb);
 CREATE TEMP TABLE listing_location_evidence(source text,external_id text,observation_id int,evidence jsonb);
 CREATE TEMP TABLE offer_galleries(source text,external_id text,canonical_url text,image_urls jsonb,image_prefix text);
 CREATE TEMP TABLE offer_events(id int,run_id int,observation_id int,transition text,old_values jsonb,new_values jsonb);
 CREATE TEMP TABLE rental_baselines(source text,offer_id bigint,scraped_at timestamptz,price_eur numeric,
   area_sqm numeric,url text,property_type text,neighborhood text,floor int);
 INSERT INTO rental_baselines VALUES
   ('imot',11,'2024-12-01 10:00Z',300,50,'url','Office','Center',1),
   ('imot',12,'2024-12-01 10:00Z',500,50,'url','Office','Center',1);
 INSERT INTO ingestion_runs(id,source,observed_at)
 SELECT i,'imot_sale','2025-01-01 00:00Z'::timestamptz+(i-1)*interval '1 hour' FROM generate_series(1,123) i;
 INSERT INTO ingestion_runs(id,source,observed_at)
 VALUES (201,'imot','2025-01-01 00:00Z'),(202,'imot','2025-01-01 01:00Z');
 INSERT INTO offer_observations
 SELECT id,id,source,'11',observed_at,NULL,'url',jsonb_build_object(
   'price_eur',CASE WHEN id=201 THEN 900 WHEN id=202 THEN 850 WHEN id%2=0 THEN 180000 ELSE 200000 END,
   'area_sqm',50,'vat','unknown','currency','EUR','floor',1,'property_type','Office',
   'transaction',CASE WHEN id>200 THEN 'rent' ELSE 'sale' END,'period',CASE WHEN id>200 THEN 'month' ELSE 'total' END)
 FROM ingestion_runs WHERE id NOT IN (122,123);
 INSERT INTO offer_events SELECT id,id,id,CASE WHEN id IN (1,201) THEN 'new' ELSE 'price_changed' END,
   lag(fields) OVER (PARTITION BY source ORDER BY id),fields FROM offer_observations;
 INSERT INTO offers VALUES
   ('imot_sale','11',121,NULL,0,NULL,'active','2025-01-01 00:00Z','2025-01-06 01:00Z',NULL),
   ('imot','11',202,NULL,0,NULL,'active','2025-01-01 00:00Z','2025-01-01 01:00Z',NULL);`)
	type detail struct {
		Offers []struct {
			FirstSeen *time.Time `json:"first_seen"`
			ScrapedAt time.Time  `json:"scraped_at"`
			Asking    map[string]any
			History   []any
		}
		Events []any
	}
	read := func(sale bool, id string) detail {
		t.Helper()
		handler := SaleOffers(pool, zaptest.NewLogger(t))
		if !sale {
			handler = RentalOffers(pool, zaptest.NewLogger(t), false)
		}
		w := httptest.NewRecorder()
		handler(w, httptest.NewRequest(http.MethodGet, "/?view=detail&offer_source=imot&offer="+id, nil))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var got detail
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		require.Len(t, got.Offers, 1)
		return got
	}
	assertHour := func(value any, hour int) {
		t.Helper()
		at, err := time.Parse(time.RFC3339, value.(string))
		require.NoError(t, err)
		require.Equal(t, time.Date(2025, 1, 1, hour, 0, 0, 0, time.UTC), at.UTC())
	}
	ask := func() map[string]any { return read(true, "11").Offers[0].Asking }
	full := read(true, "11")
	first := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	require.NotNil(t, full.Offers[0].FirstSeen)
	require.Equal(t, first, full.Offers[0].FirstSeen.UTC())
	require.Equal(t, first.Add(121*time.Hour), full.Offers[0].ScrapedAt.UTC())
	require.Len(t, full.Offers[0].History, 100)
	require.Len(t, full.Events, 50)
	s := full.Offers[0].Asking
	assertHour(s["first_at"], 0)
	assertHour(s["last_at"], 121)
	assertHour(s["first_cut_at"], 1)
	require.EqualValues(t, 200000, s["first_eur"])
	require.EqualValues(t, 200000, s["last_eur"])
	require.EqualValues(t, 60, s["cuts"])
	require.EqualValues(t, 60, s["rises"])
	require.Nil(t, read(false, "12").Offers[0].FirstSeen)
	rental := read(false, "11").Offers[0]
	require.NotNil(t, rental.FirstSeen)
	require.Equal(t, first, rental.FirstSeen.UTC()) // Excludes the older baseline.
	rent := rental.Asking
	assertHour(rent["first_at"], 0)
	require.EqualValues(t, 900, rent["first_eur"])
	require.EqualValues(t, 850, rent["last_eur"])

	exec("UPDATE offers SET missing_count=1 WHERE source='imot_sale'")
	require.Equal(t, s, ask())
	exec(`UPDATE offers SET lifecycle='withdrawn',missing_count=3 WHERE source='imot_sale';
 INSERT INTO offer_events VALUES (123,123,121,'withdrawn',NULL,NULL)`)
	require.Equal(t, s, ask())
	exec(`UPDATE offers SET lifecycle='active',missing_count=0 WHERE source='imot_sale';
 DELETE FROM offer_events WHERE id=123;
 UPDATE offer_events SET transition='relisted' WHERE id=119`)
	returned := read(true, "11").Offers[0]
	require.Equal(t, full.Offers[0].FirstSeen, returned.FirstSeen)
	relisted := returned.Asking
	assertHour(relisted["first_at"], 118)
	assertHour(relisted["first_cut_at"], 119)
	require.EqualValues(t, 1, relisted["cuts"])
	require.EqualValues(t, 1, relisted["rises"])
	exec("UPDATE offer_events SET transition='price_changed' WHERE id=119")
	exec("UPDATE ingestion_runs SET mode='replay' WHERE id=118")
	require.Equal(t, relisted, ask())
	exec("UPDATE ingestion_runs SET mode='collect',scope_hash='old' WHERE id=118")
	require.Equal(t, relisted, ask())
	exec("UPDATE ingestion_runs SET scope_hash='city' WHERE id=118")
	for _, edit := range []string{
		`{"vat":"excluded"}`, `{"floor":2}`, `{"floor":null}`, `{"area_sqm":60}`,
		`{"property_type":"Shop"}`, `{"period":"month"}`, `{"transaction":"rent"}`,
		`{"price_from":true}`, `{"price_eur":null}`, `{"price_eur":0}`, `{"currency":"USD"}`,
	} {
		exec("UPDATE offer_observations SET fields=fields||$1::jsonb WHERE id=118", edit)
		require.Equal(t, relisted, ask(), edit)
		exec("UPDATE offer_observations SET fields=(SELECT fields FROM offer_observations WHERE id=116) WHERE id=118")
	}
	for _, edit := range []string{
		`{"price_eur":null}`, `{"price_eur":0}`, `{"price_from":true}`, `{"currency":"USD"}`,
		`{"price_usd":1200}`, `{"area_sqm":null}`, `{"area_max_sqm":80}`,
	} {
		exec("UPDATE offer_observations SET fields=fields||$1::jsonb WHERE id=121", edit)
		require.Nil(t, ask(), edit)
		exec("UPDATE offer_observations SET fields=(SELECT fields FROM offer_observations WHERE id=119) WHERE id=121")
	}
	exec("UPDATE offers SET current_observation=120 WHERE source='imot_sale'")
	require.Nil(t, ask())
	exec(`UPDATE offers SET current_observation=121 WHERE source='imot_sale';
 UPDATE ingestion_runs SET mode='replay' WHERE id=122`)
	require.Nil(t, ask())
	exec(`UPDATE ingestion_runs SET mode='collect' WHERE id=122;
 UPDATE offer_events SET transition='relisted' WHERE id=121`)
	unchanged := ask()
	assertHour(unchanged["first_at"], 120)
	assertHour(unchanged["last_at"], 121)
	require.Nil(t, unchanged["first_cut_at"])
	require.EqualValues(t, 0, unchanged["cuts"])
	exec("UPDATE offers SET last_seen='2025-01-06 00:00Z' WHERE source='imot_sale'")
	require.Nil(t, ask())
}
