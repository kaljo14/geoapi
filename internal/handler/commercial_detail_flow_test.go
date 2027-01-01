package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zaptest"
)

// Exercise the boundary between the actual Python batch reader, the Go worker,
// PostgreSQL and the public handler. Both markets deliberately share an ID.
// The reader's only input is an invented Bulgarian page, with decoy addresses
// in the vendor panel and JSON-LD. It cannot issue a request.
func TestCommercialDetailFlow(t *testing.T) {
	python := os.Getenv("INGEST_TEST_PYTHON")
	if python == "" {
		t.Skip("set INGEST_TEST_PYTHON to the interpreter with scraper dependencies")
	}
	db := newLocationFixture(t)
	db.migrate("000059_offer_galleries.up")
	db.migrate("000060_gallery_prefix.up")
	db.migrate("000072_commercial_evidence.up")
	db.exec(`ALTER TABLE offer_observations ADD source text, ADD external_id text, ADD run_id int,
 ADD observed_at timestamptz DEFAULT now(), ADD geo_source text;
 CREATE TABLE ingestion_runs(id int PRIMARY KEY, source text,scope_hash text DEFAULT 'city',
 observed_at timestamptz DEFAULT now(),status text DEFAULT 'complete',mode text DEFAULT 'collect');
 CREATE TABLE offer_events(id int,run_id int,observation_id bigint,transition text,old_values jsonb,new_values jsonb);
 CREATE TABLE rental_baselines(source text,offer_id bigint,scraped_at timestamptz,price_eur numeric,
 area_sqm numeric,url text,property_type text,neighborhood text,floor int);
 INSERT INTO ingestion_runs(id,source) VALUES (1,'imot'),(2,'imot_sale');
 INSERT INTO offers(source,external_id,current_observation,first_seen,last_seen)
 SELECT source,'111111111111111',id,now(),now() FROM ingestion_runs;
 INSERT INTO offer_observations(id,source,external_id,run_id,canonical_url,fields)
 SELECT id,source,'111111111111111',id, 'https://www.imot.bg/obiava-' ||
 CASE WHEN id=1 THEN '2m111111111111111-dava-pod-naem-magazin' ELSE '1m111111111111111-prodava-ofis' END ||
 '-grad-sofiya-tsentar-ul-testova',
 '{"neighborhood":"Център","area_sqm":"52.50","price_eur":"1100.00","currency":"EUR","vat":"unknown"}'::jsonb ||
 CASE WHEN id=1 THEN '{"property_type":"Магазин","transaction":"rent","period":"month"}'::jsonb
 ELSE '{"property_type":"Офис","transaction":"sale","period":"total"}' END FROM ingestion_runs;
 INSERT INTO offer_events SELECT id,run_id,id,'new',NULL,fields FROM offer_observations;`)
	ctx := t.Context()
	save := func(id int64, status string) {
		t.Helper()
		target := galleryTarget{Observation: id}
		require.NoError(t, db.pool.QueryRow(ctx, "SELECT source,external_id,canonical_url FROM offer_observations WHERE id=$1", id).
			Scan(&target.Source, &target.ID, &target.URL))
		reader := exec.CommandContext(ctx, python, "-B", "-c", `
import json, sys
from gallery import process_batch
from test_commercial_detail import panel
url, status = sys.argv[1:]
class Fixture:
    def fetch(self, url):
        if status == "removed":
            raise ValueError("HTTP 410")
        key = url.split("obiava-")[1].split("-")[0]
        if "-prodava-" in url:
            return panel("3-ти от 5", "Цената е без ДДС", key=key, url=url, heading="Продава ОФИС")
        return panel(key=key, url=url)
process_batch("imot", Fixture(), [json.dumps(url)], locations=True)
`, target.URL, status)
		reader.Dir = "../../scraper"
		body, err := reader.CombinedOutput()
		require.NoError(t, err, string(body))
		photos, evidence, err := splitGallery(body)
		require.NoError(t, err)
		require.NoError(t, storeEvidence(ctx, db.pool, target, evidence))
		require.NoError(t, storeGallery(ctx, db.pool, target, photos))
	}
	read := func(sale bool) map[string]any {
		t.Helper()
		serve := RentalOffers(db.pool, zaptest.NewLogger(t), false)
		if sale {
			serve = SaleOffers(db.pool, zaptest.NewLogger(t))
		}
		rec := httptest.NewRecorder()
		serve(rec, httptest.NewRequest(http.MethodGet, "/?view=detail&offer_source=imot&offer=111111111111111", nil))
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		for _, private := range []string{"Грешна", "Тайна", "property_road", "review_road", "street_hint", "68134."} {
			require.NotContains(t, rec.Body.String(), private)
		}
		var response struct{ Offers []map[string]any }
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
		require.Len(t, response.Offers, 1)
		offer := response.Offers[0]
		for _, field := range []string{"lat", "lng", "resolution", "floor", "address_text"} {
			require.Nil(t, offer[field])
		}
		require.Equal(t, "unknown", offer["vat"])
		require.EqualValues(t, 1100, offer["price_eur"])
		return offer
	}
	save(1, "ok")
	save(2, "ok")
	for _, tc := range []struct {
		sale     bool
		obs, vat string
		floor    float64
	}{{false, "1", "not_charged", 0}, {true, "2", "excluded", 3}} {
		offer := read(tc.sale)
		require.Equal(t, map[string]any{"kind": "ul", "name": "testova", "source": "imot_url"}, offer["street_clue"])
		info, ok := offer["commercial_evidence"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, true, info["review_only"])
		require.Equal(t, tc.obs, info["observation_id"])
		require.Equal(t, "ул. Тестова", info["street_label"])
		require.Equal(t, map[string]any{"status": "structured", "value": tc.floor}, info["floor"])
		require.Equal(t, map[string]any{"status": "structured", "value": tc.vat}, info["vat"])
	}
	save(1, "removed")
	gone := read(false)
	require.Nil(t, gone["commercial_evidence"])
	require.Nil(t, gone["street_clue"])
	require.NotNil(t, read(true)["commercial_evidence"])
	db.exec("UPDATE offers SET missing_count=1 WHERE source='imot_sale'")
	missed := read(true)
	require.Nil(t, missed["commercial_evidence"])
	require.Nil(t, missed["street_clue"])
}
