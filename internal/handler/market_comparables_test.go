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

func TestShopRentBenchmark(t *testing.T) {
	db := os.Getenv("RENTAL_TEST_DATABASE_URL")
	if db == "" {
		t.Skip("set RENTAL_TEST_DATABASE_URL for comparable shop rents")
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

	// Offer 1 is a secondary ad. Address #1 is an unrelated peer. Offers
	// 14 and 15 repeat the subject and a peer on another portal.
	exec(`
 CREATE TEMP TABLE sources(source text,last_successful_cursor timestamptz);
 CREATE TEMP TABLE ingestion_runs(source text,started_at timestamptz,status text,counts jsonb);
 CREATE TEMP TABLE offers(source text,external_id text,current_observation int,property_group text,missing_count int,
   location geometry(Point,4326),lifecycle text,first_seen timestamptz,last_seen timestamptz,location_rule text);
 CREATE TEMP VIEW located_offers AS SELECT * FROM offers;
 CREATE TEMP TABLE offer_observations(id int PRIMARY KEY,source text,external_id text,geo_source text,canonical_url text,fields jsonb);
 CREATE TEMP TABLE offer_galleries(source text,external_id text,canonical_url text,image_urls jsonb,image_prefix text);
 INSERT INTO offers
 SELECT CASE WHEN i IN (2,14) THEN 'address' ELSE 'imot' END,
   CASE WHEN i=2 THEN '1' ELSE i::text END,i,
   CASE WHEN i IN (1,14) THEN 'subject' WHEN i IN (2,15) THEN 'unit' END,
   CASE WHEN i=16 THEN 1 ELSE 0 END,NULL,CASE WHEN i=17 THEN 'withdrawn' ELSE 'active' END,
   '2026-03-01 00:00Z', '2026-03-16 00:00Z'::timestamptz + i*interval '1 hour', NULL
 FROM generate_series(1,17) i;
 INSERT INTO offer_observations
 SELECT i,source,external_id,NULL,'url',jsonb_build_object(
   'currency','EUR','transaction','rent','period','month','vat','excluded','area_sqm',sqm,
   'price_eur',CASE WHEN i=1 THEN 1800 ELSE (i+8)*sqm END,
   'neighborhood',CASE WHEN i=2 THEN 'Center' WHEN i IN (12,13) THEN 'Лозенец' ELSE 'Център' END,
   'property_type',CASE WHEN i=2 THEN 'Shop' ELSE 'Магазин' END)
 FROM offers CROSS JOIN LATERAL (SELECT current_observation AS i) n
 CROSS JOIN LATERAL (SELECT CASE WHEN i=2 THEN 80 WHEN i=11 THEN 120 ELSE 100 END AS sqm) areas;`)

	type result struct {
		Comparison map[string]any
		Offers     []struct {
			Source       string
			ID           int `json:"offer_id"`
			Neighborhood string
		}
	}
	read := func(sale bool, filter string) result {
		t.Helper()
		serve := RentalOffers(pool, zaptest.NewLogger(t), false)
		if sale {
			serve = SaleOffers(pool, zaptest.NewLogger(t))
		}
		w := httptest.NewRecorder()
		serve(w, httptest.NewRequest(http.MethodGet, "/?view=comparables&offer_source=imot&offer=1"+filter, nil))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var got result
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		return got
	}

	// District rates are 10 through 19, and city rates 10 through 21.
	page := read(false, "&limit=1")
	require.Len(t, page.Offers, 1)
	require.Equal(t, "address", page.Offers[0].Source)
	require.Equal(t, 1, page.Offers[0].ID)
	stats := page.Comparison
	require.Equal(t, "Център", stats["district"])
	require.Equal(t, "excluded", stats["vat"])
	for key, expected := range map[string]float64{
		"rate": 18, "sample": 10, "median": 14.5, "p25": 12.25, "p75": 16.75, "delta_pct": 24.1,
		"median_monthly_eur": 1450, "monthly_delta_eur": 350, "city_sample": 12, "city_median": 15.5, "portal_count": 2,
	} {
		require.Equal(t, expected, stats[key], key)
	}
	for key, hour := range map[string]int{"oldest": 2, "latest": 11} {
		at, err := time.Parse(time.RFC3339, stats[key].(string))
		require.NoError(t, err)
		require.Equal(t, hour, at.UTC().Hour())
	}
	rest := read(false, "&after_source=address&after_offer=1")
	require.Equal(t, stats, rest.Comparison)
	require.Len(t, rest.Offers, 9)
	for _, peer := range rest.Offers {
		require.Equal(t, "Център", peer.Neighborhood)
		require.Equal(t, "imot", peer.Source)
		require.True(t, peer.ID >= 3 && peer.ID <= 11)
	}

	// A broader sample never fills in a district price or a subject delta.
	thin := read(false, "&band=10").Comparison
	require.EqualValues(t, 8, thin["sample"])
	require.EqualValues(t, 10, thin["city_sample"])
	require.EqualValues(t, 15.5, thin["city_median"])
	for _, key := range []string{"p25", "p75", "median", "delta_pct", "median_monthly_eur", "monthly_delta_eur"} {
		require.Contains(t, thin, key)
		require.Nil(t, thin[key])
	}
	single := read(false, "&source=address").Comparison
	require.EqualValues(t, 1, single["sample"])
	require.EqualValues(t, 1, single["portal_count"])
	require.EqualValues(t, 1, single["city_sample"])
	require.Nil(t, single["city_median"])

	// Compute the difference from the displayed rent even at a half cent.
	exec(`UPDATE offer_observations SET fields=fields||'{"area_sqm":100.01}' WHERE id=1`)
	fractional := read(false, "&band=30").Comparison
	require.EqualValues(t, 1450.15, fractional["median_monthly_eur"])
	require.EqualValues(t, 349.85, fractional["monthly_delta_eur"])
	exec(`UPDATE offer_observations SET fields=fields||'{"neighborhood":"Витоша"}' WHERE id=1`)
	noLocal := read(false, "&band=30")
	require.Empty(t, noLocal.Offers)
	require.EqualValues(t, 0, noLocal.Comparison["sample"])
	require.EqualValues(t, 0, noLocal.Comparison["portal_count"])
	require.Nil(t, noLocal.Comparison["median"])
	require.Nil(t, noLocal.Comparison["oldest"])
	require.EqualValues(t, 15.5, noLocal.Comparison["city_median"])

	exec(`UPDATE offer_observations SET fields=fields||'{"area_sqm":100,"neighborhood":"Център","price_eur":1100}' WHERE id=1`)
	lower := read(false, "").Comparison
	require.EqualValues(t, -24.1, lower["delta_pct"])
	require.EqualValues(t, -350, lower["monthly_delta_eur"])
	for _, patch := range []string{
		`{"currency":"USD"}`, `{"period":"week"}`, `{"transaction":"sale"}`, `{"period":null}`, `{"price_usd":900}`,
		`{"vat":"invalid"}`, `{"area_max_sqm":101}`, `{"price_from":true}`, `{"area_sqm":0}`, `{"neighborhood":""}`,
	} {
		exec(`UPDATE offer_observations SET fields=(SELECT fields FROM offer_observations WHERE id=4)||$1::jsonb WHERE id IN (1,3)`, patch)
		require.Nil(t, read(false, "").Comparison, patch)
		exec(`UPDATE offer_observations SET fields=(SELECT fields FROM offer_observations WHERE id=4) WHERE id=1`)
		require.EqualValues(t, 9, read(false, "").Comparison["sample"], patch)
	}
	exec(`UPDATE offer_observations SET fields=fields||'{"vat":"unknown"}' WHERE id IN (1,5);
 UPDATE offer_observations SET fields=fields-'vat' WHERE id=6;
 UPDATE offer_observations SET fields=fields||'{"vat":"included"}' WHERE id=7;`)
	unknown := read(false, "").Comparison
	require.EqualValues(t, 2, unknown["sample"])
	require.EqualValues(t, 2, unknown["city_sample"])

	// Keep the sale comparison contract free of monthly rental figures.
	exec(`UPDATE offers SET source=source||'_sale';
 UPDATE offer_observations SET source=source||'_sale',fields=fields||'{"period":"total","transaction":"sale"}'`)
	sale := read(true, "").Comparison
	require.EqualValues(t, 2, sale["sample"])
	require.NotContains(t, sale, "city_sample")
	require.NotContains(t, sale, "median_monthly_eur")
}
