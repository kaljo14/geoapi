package handler

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/neofyis/geopulse/migrations"
)

func TestGalleryPersistence(t *testing.T) {
	url := os.Getenv("RENTAL_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set RENTAL_TEST_DATABASE_URL to run gallery storage tests")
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
	exec := func(query string) {
		t.Helper()
		if _, err := pool.Exec(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TEMP TABLE offers(source text,external_id text,current_observation bigint,lifecycle text,first_seen timestamptz,last_changed timestamptz,PRIMARY KEY(source,external_id));
 CREATE TEMP TABLE offer_observations(id bigint,canonical_url text);
 INSERT INTO offers VALUES ('address','123',1,'active',now(),now()),('address','124',1,'withdrawn',now(),now());
 INSERT INTO offer_observations VALUES (1,'https://address.bg/offer123');
 SET search_path=pg_temp`)
	migration, err := migrations.FS.ReadFile("000059_offer_galleries.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(string(migration))
	pending := func(want int) {
		t.Helper()
		var count int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM ("+pendingGalleries+") q", []string{"address"}).Scan(&count); err != nil || count != want {
			t.Fatalf("pending=%d want %d: %v", count, want, err)
		}
	}
	pending(1)
	target := galleryTarget{"address", "123", "https://address.bg/offer123"}
	for _, data := range []string{`["first","second"]`, "[]", "null"} {
		if err := storeGallery(ctx, pool, target, []byte(data)); err != nil {
			t.Fatal(err)
		}
		pending(0)
		w := httptest.NewRecorder()
		listingPhotos(w, httptest.NewRequest("GET", "/?view=photos&offer_source=address&offer=123", nil), pool, false)
		var urls []string
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &urls) != nil || len(urls) != 2 || urls[1] != "second" {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	exec("UPDATE offers SET last_changed=now()")
	pending(1)
}
