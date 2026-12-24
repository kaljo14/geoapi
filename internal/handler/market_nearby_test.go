package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestNearbyValidation(t *testing.T) {
	for _, tc := range []struct {
		method, query, body string
		sale                bool
	}{
		{"GET", "?view=nearby&lat=42.69&lng=23.32", "", false},
		{"POST", "", `{"view":"nearby","lat":"42.69","lng":"23.32"}`, true},
		{"POST", "", `{"view":"nearby","lat":"NaN","lng":"23.32"}`, false},
		{"POST", "", `{"view":"nearby","lat":"42.69","lng":"-Inf"}`, false},
		{"POST", "", `{"view":"nearby","lat":"23.32","lng":"42.69"}`, false},
		{"POST", "", `{"view":"nearby","lat":"42.69","lng":"23.32","radius":"5000"}`, false},
		{"POST", "", `{"view":"nearby","lat":"42.69","lng":"23.32"}{}`, false},
		{"POST", "", `{"view":"nearby","lat":"42.69","lng":"23.32"}x`, false},
		{"POST", "?lat=42.69", `{"view":"nearby","lat":"42.69","lng":"23.32"}`, false},
	} {
		r := httptest.NewRequest(tc.method, "/api/rental-offers"+tc.query, strings.NewReader(tc.body))
		w := httptest.NewRecorder()
		require.True(t, readMarketView(w, r, nil, zap.NewNop(), tc.sale, 0))
		require.Equal(t, 400, w.Code)
	}
}

func TestNearbySites(t *testing.T) {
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
	_, err = pool.Exec(ctx, `CREATE TEMP TABLE places (place_id text, category text, name text, business_status text, lat float8,lng float8,scraped_at timestamptz);
 INSERT INTO places SELECT i::text,'grocery store','Shop '||i,'OPERATIONAL',42.69+i*.0001,23.32,'2026-03-16' FROM generate_series(1,12) i;
 INSERT INTO places VALUES ('a','gym','Across town','OPERATIONAL',42.71,23.32,now()),
 ('b','carwash','Closed','CLOSED_PERMANENTLY',42.69,23.32,now()),
 ('c','barbershop','Bad coordinates','OPERATIONAL',0,0,now()),
 ('d','gym','just outside','OPERATIONAL',42.69451,23.32,now()),
 ('e','grocery store','just inside','OPERATIONAL',42.69449,23.32,now());`)
	require.NoError(t, err)
	r := httptest.NewRequest(http.MethodPost, "/api/rental-offers", strings.NewReader(`{"view":"nearby","lat":"42.69","lng":"23.32"}`))
	w := httptest.NewRecorder()
	RentalOffers(pool, zap.NewNop(), false)(w, r)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	require.Equal(t, "nearby", w.Header().Get("X-Market-View"))
	var result struct {
		Radius     int
		Categories []struct {
			Category   string
			Count      *int
			Latest     *string
			Businesses []struct {
				Name   string
				Metres int
			}
		}
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	require.Equal(t, 500, result.Radius)
	require.Len(t, result.Categories, 4)
	shop, barber, gym, car := result.Categories[0], result.Categories[1], result.Categories[2], result.Categories[3]
	require.Equal(t, 13, *shop.Count)
	require.NotNil(t, shop.Latest)
	require.Len(t, shop.Businesses, 10)
	require.Equal(t, "Shop 1", shop.Businesses[0].Name)
	require.Equal(t, 11, shop.Businesses[0].Metres)
	require.Nil(t, barber.Count)
	require.Equal(t, 0, *gym.Count)
	require.Nil(t, car.Count)
}
