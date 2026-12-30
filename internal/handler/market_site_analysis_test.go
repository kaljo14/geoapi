package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestSiteAnalysisValidation(t *testing.T) {
	const valid = `{"view":"site-analysis","pins":"[[23.32,42.69]]"}`
	for _, tc := range []struct {
		method, query, body string
		sale                bool
	}{
		{"GET", "?view=site-analysis&pins=[]", "", false},
		{"POST", "?pins=[]", valid, false},
		{"POST", "", valid, true},
		{"POST", "", valid + valid, false},
		{"POST", "", `{"view":"site-analysis","pins":[[23.32,42.69]]}`, false},
		{"POST", "", `{"view":"site-analysis","pins":"[[23.32,42.69]]","radius":"1000"}`, false},
		{"POST", "", `{"view":"site-analysis","pins":"[[23.32,42.69]]","query":"x"}`, false},
	} {
		r := httptest.NewRequest(tc.method, "/api/rental-offers"+tc.query, strings.NewReader(tc.body))
		w := httptest.NewRecorder()
		require.True(t, readMarketView(w, r, nil, zap.NewNop(), tc.sale, 0))
		require.Equal(t, http.StatusBadRequest, w.Code)
	}
	for _, pins := range []string{
		"", "null", "[]", "[[23.32]]", "[[23.32,42.69,1]]", "[23.32,42.69]",
		"[[42.69,23.32]]", "[[23.32,42.86]]", "[[23.32,null]]", "[[NaN,42.69]]",
		"[[23.32,42.69],[23.61,42.69]]", `[["23.32",42.69]]`,
		"[" + strings.Repeat("[23.32,42.69],", 5) + "[23.32,42.69]]",
		"[[23.32,42.69]]" + strings.Repeat(" ", 512),
	} {
		_, err := marketParams(map[string][]string{"view": {"site-analysis"}, "pins": {pins}}, false)
		require.Error(t, err, pins)
	}
}

type analysisSite struct {
	Index      int
	Categories []struct {
		Count          *int
		Oldest, Latest *time.Time
		Businesses     []struct{ Seen time.Time }
	}
	Population struct {
		Estimate *int
		Coverage *float64 `json:"coverage_pct"`
		Cells    int
		Vintage  *string
		Reason   string
	}
	Transit struct {
		Count *int
		Stops []struct {
			ID     string
			Metres int
		}
		Start   *string `json:"feed_start"`
		End     *string `json:"feed_end"`
		Service *string `json:"service_date"`
		Hourly  []struct{ Trips, Routes int }
		Reason  string
	}
	Destinations struct {
		Source, Method, Vintage, Reason string
		Records                         int
		Count                           *int
		Areas                           []struct {
			ID, Kind, Name string
			Metres         int
		}
	}
	Parking struct {
		Records int
		Zones   []string
		Vintage *string
		Reason  string
	}
}

func TestSiteAnalysis(t *testing.T) {
	db := os.Getenv("RENTAL_TEST_DATABASE_URL")
	if db == "" {
		t.Skip("set RENTAL_TEST_DATABASE_URL for PostGIS site analysis")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(db)
	require.NoError(t, err)
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	defer pool.Close()
	exec := func(query string) {
		t.Helper()
		_, err := pool.Exec(ctx, query)
		require.NoError(t, err)
	}
	run := func(pins string, n int) []analysisSite {
		t.Helper()
		body, err := json.Marshal(map[string]string{"view": "site-analysis", "pins": pins})
		require.NoError(t, err)
		r := httptest.NewRequest(http.MethodPost, "/api/rental-offers", bytes.NewReader(body))
		w := httptest.NewRecorder()
		RentalOffers(pool, zap.NewNop(), false)(w, r)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
		require.Equal(t, "site-analysis", w.Header().Get("X-Market-View"))
		var result struct {
			Radius int
			At     time.Time `json:"analysed_at"`
			Sites  []analysisSite
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		require.Equal(t, 500, result.Radius)
		require.False(t, result.At.IsZero())
		require.Len(t, result.Sites, n)
		for i, s := range result.Sites {
			require.Equal(t, i+1, s.Index)
			require.Len(t, s.Categories, 4)
		}
		return result.Sites
	}
	const one = "[[23.32,42.69]]"
	exec(`SET TIME ZONE 'Europe/Sofia';
 CREATE TEMP TABLE places(place_id text,category text,name text,business_status text,lat float8,lng float8,scraped_at timestamp);
 CREATE TEMP TABLE surface_stops(stop_id text,stop_name text,geom geometry(Point,4326),snapshot_id bigint);
 CREATE TEMP TABLE surface_publication(active bigint);
 CREATE TEMP TABLE surface_snapshots(id bigint,service_date date,feed_start date,feed_end date,service_hours smallint);
 CREATE TEMP TABLE surface_pickups(snapshot_id bigint,stop_id text,service_hour smallint,trip_no integer,route_id text);
 CREATE TEMP TABLE parking_current(zone text,geom geometry);
 CREATE TEMP TABLE sofia_destinations_20261226(osm text PRIMARY KEY,kind text,name text,geom geometry);
 CREATE TEMP TABLE sofia_census_2021(geometry geometry, population integer);`)
	empty := run(one, 1)[0]
	require.Nil(t, empty.Population.Coverage)
	require.Nil(t, empty.Transit.Count)
	require.Empty(t, empty.Transit.Stops)
	require.Nil(t, empty.Destinations.Count)
	require.Empty(t, empty.Destinations.Areas)
	require.Equal(t, "no_data", empty.Destinations.Reason)
	require.Equal(t, "no_data", empty.Transit.Reason)
	require.Nil(t, empty.Parking.Zones)
	require.Nil(t, empty.Categories[0].Count)
	// A 2 km square with 4,000 residents yields about 785 in a 500 m circle.
	exec(`INSERT INTO sofia_census_2021
 SELECT ST_Transform(ST_MakeEnvelope(ST_X(p)-1000,ST_Y(p)-1000,ST_X(p)+1000,ST_Y(p)+1000,3035),4326),n
 FROM (SELECT ST_Transform(ST_SetSRID(ST_Point(x,42.69),4326),3035) AS p,n
       FROM (VALUES (23.32,4000),(23.36,0)) v(x,n)) points;
 INSERT INTO places VALUES ('shop','grocery store','Shop','OPERATIONAL',42.69,23.32,'2026-03-16 12:00:00'),
 ('gone','gym','Gone','CLOSED_PERMANENTLY',42.69,23.32,'2026-03-16');
 INSERT INTO surface_publication VALUES (1);
 INSERT INTO surface_snapshots VALUES (1,current_date,'20260131','20270131');
 INSERT INTO surface_stops SELECT i::text,'Stop '||i,ST_SetSRID(ST_Point(23.32,42.69+i*.0001),4326),1 FROM generate_series(1,12) i;
 INSERT INTO surface_stops VALUES ('1','Stop 1',ST_SetSRID(ST_Point(23.32,42.6901),4326),1),
 ('unpublished','Other',ST_SetSRID(ST_Point(23.32,42.69),4326),2),
 ('inside','Edge',ST_SetSRID(ST_Point(23.32,42.69449),4326),1),
 ('outside','Edge',ST_SetSRID(ST_Point(23.32,42.69450),4326),1);
 INSERT INTO sofia_destinations_20261226
 SELECT 'way/'||i,'school','School '||i,ST_MakeEnvelope(23.321+i*.0001,42.689,23.34,42.691,4326)
 FROM generate_series(1,11) i;
 INSERT INTO sofia_destinations_20261226 VALUES
  ('relation/3','park','Park',ST_MakeEnvelope(23.319,42.689,23.321,42.691,4326)),
  ('way/12','marketplace','Inside',ST_MakeEnvelope(23.319,42.69449,23.321,42.695,4326)),
  ('way/13','marketplace','Outside',ST_MakeEnvelope(23.319,42.69450,23.321,42.695,4326)),
  ('way/14','school','Edge of crop',ST_MakeEnvelope(23.520,42.689,23.524,42.691,4326));
 INSERT INTO parking_current VALUES ('green',ST_MakeEnvelope(23.31,42.68,23.33,42.70,4326)),
 ('blue',ST_MakeEnvelope(23.39,42.68,23.41,42.70,4326));`)
	sites := run("[[23.32,42.69],[23.36,42.69],[23.40,42.69],[23.32,42.69],[23.6,42.85]]", 5)
	first := sites[0]
	require.Equal(t, first.Population, sites[3].Population)
	dest := first.Destinations
	require.Equal(t, dest, sites[3].Destinations)
	require.Equal(t, "sofia_destinations_20261226", dest.Source)
	require.Equal(t, "nearest_mapped_area", dest.Method)
	require.Equal(t, "2026-12-26", dest.Vintage)
	require.Equal(t, 15, dest.Records)
	require.Equal(t, 13, *dest.Count)
	require.Len(t, dest.Areas, 10)
	require.Equal(t, "relation/3", dest.Areas[0].ID)
	require.Equal(t, "park", dest.Areas[0].Kind)
	require.Equal(t, "Park", dest.Areas[0].Name)
	require.Zero(t, dest.Areas[0].Metres)
	require.Equal(t, 90, dest.Areas[1].Metres)
	require.Zero(t, *sites[1].Destinations.Count)
	require.Equal(t, "partial_coverage", sites[4].Destinations.Reason)
	for _, s := range run("[[23.524,42.69],[23.32,42.558],[23.32,42.824]]", 3) {
		require.Equal(t, "partial_coverage", s.Destinations.Reason)
		require.Nil(t, s.Destinations.Count)
		require.Empty(t, s.Destinations.Areas)
	}
	require.Equal(t, 1, *first.Categories[0].Count)
	require.Nil(t, first.Categories[2].Count)
	shop := first.Categories[0]
	require.Equal(t, shop.Latest, shop.Oldest)
	require.Equal(t, "2026-03-16T12:00:00Z", shop.Businesses[0].Seen.UTC().Format(time.RFC3339))
	require.InDelta(t, 785, *first.Population.Estimate, 3)
	require.Equal(t, 1, first.Population.Cells)
	require.Equal(t, 100.0, *first.Population.Coverage)
	require.Equal(t, "2021", *first.Population.Vintage)
	require.Equal(t, 13, *first.Transit.Count)
	require.Len(t, first.Transit.Stops, 10)
	require.Equal(t, "1", first.Transit.Stops[0].ID)
	require.Equal(t, 111, first.Transit.Stops[9].Metres)
	require.Equal(t, "2026-01-31", *first.Transit.Start)
	require.Equal(t, "2027-01-31", *first.Transit.End)
	require.NotNil(t, first.Transit.Service)
	require.Nil(t, first.Transit.Hourly) // Legacy snapshot still supplies platforms.
	exec(`UPDATE pg_temp.surface_snapshots SET service_hours=26;
 INSERT INTO surface_pickups VALUES
   (1,'1',8,1,'A5'), (1,'2',8,1,'A5'), (1,'inside',8,2,'A5'), (1,'12',8,3,'A7'),
   (1,'outside',8,4,'A8'), (2,'1',8,5,'A9'), (1,'1',25,1,'A5');`)
	service := run("[[23.32,42.69],[23.36,42.69],[23.32,42.69]]", 3)
	hours := service[0].Transit.Hourly
	require.Len(t, hours, 26)
	require.Equal(t, hours, service[2].Transit.Hourly)
	require.Equal(t, 3, hours[8].Trips)
	require.Equal(t, 2, hours[8].Routes)
	require.Equal(t, 1, hours[25].Trips)
	require.Zero(t, hours[1].Trips)
	require.Len(t, service[1].Transit.Hourly, 26)
	require.Zero(t, service[1].Transit.Hourly[8].Trips)
	require.Equal(t, []string{"green"}, first.Parking.Zones)
	require.Equal(t, 2, first.Parking.Records)
	require.Equal(t, "2026-12-24", *first.Parking.Vintage)
	require.Equal(t, 0, *sites[1].Population.Estimate)
	require.Equal(t, 0, *sites[1].Categories[0].Count)
	require.Equal(t, 0, *sites[1].Transit.Count)
	require.Equal(t, []string{}, sites[1].Parking.Zones)
	require.Equal(t, []string{"blue"}, sites[2].Parking.Zones)
	require.Nil(t, sites[2].Population.Estimate)
	require.Equal(t, "no_data", sites[2].Population.Reason)

	exec(`INSERT INTO sofia_census_2021 SELECT * FROM pg_temp.sofia_census_2021 WHERE population=4000;
 UPDATE pg_temp.surface_snapshots SET service_date=current_date-1;
 INSERT INTO parking_current VALUES ('blue',ST_MakeEnvelope(23.31,42.68,23.33,42.70,4326));`)
	conflict := run(one, 1)[0]
	require.Nil(t, conflict.Population.Estimate)
	require.Equal(t, "overlapping_cells", conflict.Population.Reason)
	require.Nil(t, conflict.Transit.Count)
	require.Nil(t, conflict.Transit.Hourly)
	require.Nil(t, conflict.Transit.Start)
	require.Nil(t, conflict.Transit.End)
	require.Nil(t, conflict.Parking.Zones)
	require.Equal(t, "conflicting_zones", conflict.Parking.Reason)
	exec(`TRUNCATE pg_temp.sofia_census_2021;
 INSERT INTO sofia_census_2021 VALUES (ST_MakeEnvelope(23.30,42.67,23.32,42.71,4326),1000);`)
	partial := run(one, 1)[0]
	require.Equal(t, "partial_coverage", partial.Population.Reason)
	require.InDelta(t, 50, *partial.Population.Coverage, 1)
	require.Nil(t, partial.Population.Estimate)
}
