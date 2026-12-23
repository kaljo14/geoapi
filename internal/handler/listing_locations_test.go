package handler

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/neofyis/geopulse/migrations"
)

func TestGalleryEvidenceBoundary(t *testing.T) {
	images, info, err := splitGallery([]byte(`{"photos":["a"],"location":{"category":"street"}}`))
	if err != nil || string(images) != `["a"]` || string(info) != `{"category":"street"}` {
		t.Fatal(string(images), string(info), err)
	}
	if _, _, err := splitGallery([]byte(`{"location":{}}`)); err == nil {
		t.Fatal("missing photo array")
	}
}

func TestListingLocationReview(t *testing.T) {
	url := os.Getenv("RENTAL_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set RENTAL_TEST_DATABASE_URL for PostGIS tests")
	}
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	// Keep all migration objects in an isolated schema.
	var schema string
	if err := pool.QueryRow(ctx, "SELECT 'test_locations_'||pg_backend_pid()").Scan(&schema); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE SCHEMA " + schema)
	defer exec("DROP SCHEMA " + schema + " CASCADE")
	exec("SET search_path=" + schema + ",public")
	exec(`CREATE TABLE offers(source text,external_id text,first_seen timestamptz,last_seen timestamptz,last_changed timestamptz,
 last_complete_run uuid,missing_count int DEFAULT 0,missing_since timestamptz,lifecycle text DEFAULT 'active',
 current_observation bigint,property_group uuid,match_generation bigint DEFAULT 0,location geometry(Point,4326),
 PRIMARY KEY(source,external_id));
 CREATE TABLE offer_observations(id bigint PRIMARY KEY,canonical_url text,fields jsonb);
 CREATE TABLE cadastre_current(dataset_id text);
 CREATE TABLE cadastre_buildings(dataset_id text,building_id text,address text,geom geometry);
 CREATE TABLE sofiaplan_neighborhoods(properties jsonb,geom geometry);
 INSERT INTO sofiaplan_neighborhoods VALUES ('{"kvname":"ЖК. ЛОЗЕНЕЦ"}',ST_MakeEnvelope(23.30,42.66,23.36,42.70,4326));
 INSERT INTO cadastre_current VALUES ('dataset');
 INSERT INTO cadastre_buildings VALUES ('dataset','68134.1.2.3','гр. София, ул. "Тестова" №17а',ST_MakeEnvelope(23.32,42.68,23.321,42.681,4326));
 INSERT INTO offers(source,external_id,current_observation) VALUES ('imot','1',1),('imot_sale','2',2),('imot','3',3),('imot','4',4);
 INSERT INTO offer_observations SELECT i,'url','{"neighborhood":"Лозенец"}' FROM generate_series(1,4) i;`)
	migrate := func(file string) {
		b, err := migrations.FS.ReadFile(file + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		exec(string(b))
	}
	migrate("000051_cadastre_search.up")
	migrate("000061_listing_locations.up")
	check := func(sql string) {
		t.Helper()
		var ok bool
		if err := pool.QueryRow(ctx, sql).Scan(&ok); err != nil || !ok {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	store := func(key string, obs int64, payload string) {
		t.Helper()
		if err := storeEvidence(ctx, pool, galleryTarget{"imot", key, "url", obs}, json.RawMessage(payload)); err != nil {
			t.Fatal(err)
		}
	}
	store("1", 0, `{"category":"street"}`)
	check("SELECT count(*)=0 FROM listing_location_evidence")
	store("1", 1, `{"category":"address","address":"улица Тестова №17а"}`)
	store("3", 3, `{"category":"address","address":"ул. Тестова №17"}`)
	store("4", 4, `{"category":"point","point":[23.5,42.61]}`)
	check("SELECT validation='pending' FROM listing_location_candidates WHERE external_id='1'")
	check("SELECT validation='unmatched address or ID' FROM listing_location_candidates WHERE external_id='3'")
	check("SELECT validation='check district' FROM listing_location_candidates WHERE external_id='4'")
	check("SELECT count(location)=0 FROM located_offers")
	if _, err = pool.Exec(ctx, "SELECT release_location_rule('street-number-v1','tester')"); err == nil {
		t.Fatal("released without review")
	}
	exec("SELECT review_listing_location(fingerprint,'approve','tester','checked numbered address') FROM listing_location_candidates WHERE external_id='1'")
	check("SELECT count(location)=0 FROM located_offers")
	exec("SELECT release_location_rule('street-number-v1','tester')")
	check("SELECT count(location)=1 FROM located_offers")
	check("SELECT count(location)=0 FROM offers")
	exec("UPDATE cadastre_current SET dataset_id='next'")
	check("SELECT count(location)=0 FROM located_offers")
	exec("UPDATE cadastre_current SET dataset_id='dataset'")
	store("1", 1, `{"category":"missing"}`)
	check("SELECT count(location)=0 FROM located_offers")
	store("1", 1, `{"category":"building","building":"68134.1.2.3"}`)
	check("SELECT validation='pending' AND rule='cadastre-id-v1' FROM listing_location_candidates WHERE external_id='1'")
	exec(`UPDATE offers SET property_group='00000000-0000-0000-0000-000000000001' WHERE external_id IN ('1','2');
 INSERT INTO offers(source,external_id,current_observation,property_group,location)
 VALUES ('address','5',5,'00000000-0000-0000-0000-000000000001',ST_Point(23.32,42.68,4326));`)
	check("SELECT count(*)=0 FROM listing_location_candidates WHERE external_id='2' AND pt IS NOT NULL")
	store("1", 1, `{"category":"street"}`)
	check("SELECT rule='reviewed-group-v1' AND validation='pending' FROM listing_location_candidates WHERE external_id='1'")
	exec("SELECT review_listing_location(fingerprint,'approve','tester','confirmed same listing') FROM listing_location_candidates WHERE external_id='1'")
	exec("SELECT release_location_rule('reviewed-group-v1','tester')")
	check("SELECT count(location)=2 FROM located_offers")
	exec("UPDATE offers SET lifecycle='withdrawn' WHERE source='address'")
	check("SELECT location IS NULL FROM located_offers WHERE external_id='1'")
	exec("SELECT review_listing_location(fingerprint,'remove','tester','withdrawn') FROM latest_location_reviews WHERE external_id='1'")
	exec("UPDATE offers SET lifecycle='active' WHERE source='address'")
	check("SELECT location IS NULL FROM located_offers WHERE external_id='1'")
	store("1", 1, `{"category":"point","point":[23.32,42.68]}`)
	exec("SELECT review_listing_location(fingerprint,'approve','tester','verified property coordinates') FROM listing_location_candidates WHERE external_id='1'")
	exec("SELECT release_location_rule('property-point-v1','tester')")
	check("SELECT location IS NOT NULL FROM located_offers WHERE external_id='1'")
	exec(`UPDATE offer_observations SET fields='{"neighborhood":"Друг"}' WHERE id=4`)
	store("4", 4, `{"category":"point","point":[23.32,42.68]}`)
	check("SELECT location IS NULL FROM located_offers WHERE external_id='1'")
	exec("SELECT review_listing_location(fingerprint,'reject','tester','generic point') FROM listing_location_candidates WHERE external_id='1'")
	check("SELECT count(*)=0 FROM listing_location_releases WHERE rule='property-point-v1'")
	migrate("000061_listing_locations.down")
}
