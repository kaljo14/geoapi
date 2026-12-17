package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/neofyis/geopulse/migrations"
	"go.uber.org/zap"
)

func TestRentalReviewerKey(t *testing.T) {
	w := httptest.NewRecorder()
	reviewHandler(nil, zap.NewNop(), "secret")(w, httptest.NewRequest("POST", "/", nil))
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
}

// Opt in with a PostGIS test URL. Only fixtures in a fresh schema are used.
func TestRentalResolution(t *testing.T) {
	url := os.Getenv("RENTAL_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set RENTAL_TEST_DATABASE_URL to run PostGIS tests")
	}
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	schema := fmt.Sprintf("review_test_%d", time.Now().UnixNano())
	cfg.ConnConfig.RuntimeParams["search_path"] = schema + ",public"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE SCHEMA " + schema)
	defer exec("DROP SCHEMA " + schema + " CASCADE")
	exec(`CREATE TABLE offer_observations(id bigint PRIMARY KEY,fields jsonb);
 CREATE TABLE offers(source text,external_id text,current_observation bigint,location geometry(Point,4326),lifecycle text,PRIMARY KEY(source,external_id));`)
	for _, file := range []string{"000048_cadastre.up.sql", "000049_cadastre_floors.up.sql", "000050_rental_matches.up.sql"} {
		sql, err := migrations.FS.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		exec(string(sql))
	}
	exec(`INSERT INTO cadastre_datasets VALUES ('v','test',current_date),('new','test',current_date);
 INSERT INTO cadastre_current(dataset_id) VALUES ('v');
 INSERT INTO cadastre_buildings(dataset_id,building_id,geom) VALUES ('v','1.2.3.4',ST_Multi(ST_MakeEnvelope(23,42,23.001,42.001,4326)));
 INSERT INTO cadastre_units(dataset_id,building_id,unit_id,kind) VALUES ('v','1.2.3.4','1.2.3.4.5','retail');
 INSERT INTO offer_observations VALUES (1,'{"property_type":"Shop","price_eur":"800"}'),(2,'{"property_type":"Shop","price_eur":"850"}'),(3,'{"property_type":"Office"}');
 INSERT INTO offers VALUES ('address','1',1,ST_SetSRID(ST_Point(23.0005,42.0005),4326),'active'),
 ('bgproperties','1',1,NULL,'active');`)
	q := reviewRequest{Source: "address", Offer: "1", Version: "v", Building: "1.2.3.4", Reason: "fixture evidence"}
	check := func(expected string) {
		t.Helper()
		var status string
		err := pool.QueryRow(ctx, `SELECT resolution->>'status',resolution->>'fingerprint',(resolution->>'revision')::bigint FROM rental_map WHERE source=$1`, q.Source).Scan(&status, &q.Fingerprint, &q.Revision)
		if err != nil || status != expected {
			t.Fatalf("expected %s, got %s: %v", expected, status, err)
		}
	}
	h := reviewHandler(pool, zap.NewExample(), "key")
	post := func(action string, code int) {
		t.Helper()
		q.Action = action
		b, _ := json.Marshal(q)
		req := httptest.NewRequest("POST", "/", bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer key")
		w := httptest.NewRecorder()
		h(w, req)
		if code != w.Code {
			t.Fatalf("wanted %d got %d %s", code, w.Code, w.Body.String())
		}
	}
	check("needs_review")
	post("reject", 204)
	post("confirm", 409)
	check("approximate")
	q.Building = ""
	post("clear", 204)
	check("needs_review")
	q.Building = "1.2.3.4"
	post("confirm", 204)
	check("building_confirmed")
	q.Unit = "1.2.3.4.9"
	post("confirm", 409)
	q.Unit = "1.2.3.4.5"
	post("confirm", 204)
	check("unit_confirmed")
	exec("UPDATE offers SET current_observation=2")
	check("unit_confirmed")
	q.Source = "bgproperties"
	check("unlocated")
	post("confirm", 204)
	check("unit_confirmed")
	exec("UPDATE offers SET lifecycle='withdrawn';UPDATE offers SET lifecycle='active'")
	check("unlocated")
	q.Source = "address"
	check("needs_review")
	post("confirm", 204)
	exec("UPDATE offers SET current_observation=3")
	check("needs_review")
	post("confirm", 204)
	exec("UPDATE cadastre_current SET dataset_id='new'")
	check("approximate")
	post("confirm", 409)
}
