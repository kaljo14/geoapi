package handler

import (
	"context"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestListingCoverage(t *testing.T) {
	db := os.Getenv("RENTAL_TEST_DATABASE_URL")
	if db == "" {
		t.Skip("set RENTAL_TEST_DATABASE_URL for market coverage tests")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := conn.Close(ctx); err != nil {
			t.Errorf("close database: %v", err)
		}
	}()
	// The two active ads for property A should contribute only the pinned winner.
	_, err = conn.Exec(ctx, `
 CREATE TEMP TABLE offers(source text,external_id text,current_observation int,property_group text,
 missing_count int default 0, location geometry(Point,4326),lifecycle text,
 first_seen timestamptz default now(),last_seen timestamptz default now());
 CREATE TEMP VIEW located_offers AS SELECT *,NULL::text location_rule FROM offers;
 CREATE TEMP TABLE offer_observations(id int,geo_source text,canonical_url text,fields jsonb default '{}');
 INSERT INTO offers(source,external_id,current_observation,property_group,location,lifecycle) VALUES
 ('address','1',1,'A',ST_Point(23.32,42.69,4326),'active'),
 ('imot','2',2,'A',NULL,'active'),
 ('address','3',3,NULL,NULL,'active'),
 ('address','4',4,NULL,ST_Point(23.32,42.69,4326),'withdrawn'),
 ('address_sale','5',5,NULL,NULL,'active');
 INSERT INTO offer_observations(id) SELECT generate_series(1,5);`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		filter string
		sale   bool
		want   [3]int
	}{
		{"", false, [3]int{3, 2, 1}},
		{"location=mapped", false, [3]int{2, 1, 1}},
		{"source=home2u", false, [3]int{}},
		{"", true, [3]int{1, 1, 0}},
	} {
		q, _ := url.ParseQuery("view=analytics&" + tc.filter)
		args, err := marketParams(q, tc.sale)
		if err != nil {
			t.Fatal(err)
		}
		var got [3]int
		err = conn.QueryRow(ctx, analyticsBase+marketListingStats+" SELECT scraped,active,pinned FROM listing_coverage", args).Scan(&got[0], &got[1], &got[2])
		if err != nil || got != tc.want {
			t.Errorf("%+v: got %v, error %v", tc, got, err)
		}
	}
}
