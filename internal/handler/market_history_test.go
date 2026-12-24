package handler

import (
	"context"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestAnalyticsHistoryCoverage(t *testing.T) {
	db := os.Getenv("RENTAL_TEST_DATABASE_URL")
	if db == "" {
		t.Skip("set RENTAL_TEST_DATABASE_URL for historical observations")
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
	_, err = conn.Exec(ctx, `
 CREATE TEMP TABLE ingestion_runs(id int,source text,scope_hash text,observed_at timestamptz,
   counts jsonb,status text default 'complete',mode text default 'collect');
 CREATE TEMP TABLE offer_observations(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
   run_id int,source text,external_id text,fields jsonb);
 CREATE TEMP TABLE scan_reused_observations(run_id int PRIMARY KEY,observation_ids bigint[] NOT NULL);
 INSERT INTO ingestion_runs(id,source,scope_hash,observed_at,counts) VALUES
   (1,'address','old','2026-03-26 12:00Z','{"total":1}'),
   (2,'address','new','2026-03-27 12:00Z','{"total":2}'),
   (3,'address','new','2026-03-28 23:00Z','{"total":2}'),
   (4,'address_sale','new','2026-03-29 12:00Z','{"total":1}');
 INSERT INTO offer_observations(run_id,source,external_id,fields) VALUES
   (2,'address','1','{}'),
   (3,'address','1','{"price_eur":500,"area_sqm":50,"vat":"excluded"}'),
   (3,'address','2','{"price_eur":2000,"area_sqm":50,"vat":"included"}'),
   (4,'address_sale','3','{"price_eur":80000,"area_sqm":50}');`)
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		Source string
		Day    string
		Gap    string
		Active *int
		Median *float64
	}
	query := func(filter string) []row {
		t.Helper()
		params, _ := url.ParseQuery("view=analytics-history&" + filter)
		if !params.Has("pool") {
			params.Set("source", "address")
		}
		args, err := marketParams(params, false)
		if err != nil {
			t.Fatal(err)
		}
		var result struct{ History []row }
		if err := conn.QueryRow(ctx, marketHistory, args).Scan(&result); err != nil {
			t.Fatal(err)
		}
		return result.History
	}
	rows := query("vat=excluded&min_price=500&max_area=50&min_rate=10")
	if len(rows) != 4 {
		t.Fatalf("unexpected dates: %+v", rows)
	}
	for i, gap := range []string{"scope", "sparse", "missing"} {
		if rows[i].Gap != gap || rows[i].Active != nil || rows[i].Median != nil {
			t.Fatalf("incorrect gap: %+v", rows[i])
		}
	}
	last := rows[3]
	if last.Day != "2026-03-29" || last.Active == nil || *last.Active != 1 || last.Median == nil || *last.Median != 10 {
		t.Fatalf("unexpected historical sample: %+v", last)
	}
	if got := query("location=mapped&before_day=2026-03-29"); len(got) != 3 || got[2].Gap != "unsupported" {
		t.Fatalf("historical pin filter or cursor ignored: %+v", got)
	}

	_, err = conn.Exec(ctx, `
 INSERT INTO ingestion_runs(id,source,scope_hash,observed_at,counts)
 SELECT id,source,'new','2026-03-29 12:00Z','{"total":1}'
 FROM (VALUES (5,'home2u'),(6,'bgproperties'),(7,'imoti'),(8,'imot')) p(id,source);
 INSERT INTO offer_observations(run_id,source,external_id,fields)
 SELECT id,source,id::text,jsonb_build_object('price_eur',id*100,'area_sqm',50,
     'property_type','Офис','neighborhood',CASE WHEN id=8 THEN 'Лагера' ELSE 'Лозенец' END)
 FROM ingestion_runs WHERE id>=5;`)
	if err != nil {
		t.Fatal(err)
	}
	pooled := query("pool=1")
	if len(pooled) != 4 || pooled[2].Active != nil || pooled[2].Gap == "" {
		t.Fatalf("partial coverage must leave a gap: %+v", pooled)
	}
	// Rates 10, 10, 12, 14, 16, 40 have median 13, unlike the portal medians.
	if r := pooled[3]; r.Source != "all" || r.Active == nil || *r.Active != 6 || r.Median == nil || *r.Median != 13 {
		t.Fatalf("incorrect combined sample: %+v", r)
	}
	if r := query("pool=1&type=Office&district=Лозенец")[3]; r.Active == nil || *r.Active != 3 || r.Median == nil || *r.Median != 12 {
		t.Fatalf("incorrect filtered sample: %+v", r)
	}
}
