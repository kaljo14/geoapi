package handler

import (
	"encoding/json"
	"math"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zaptest"
)

func TestCommercialPinScreen(t *testing.T) {
	require.Len(t, commercialPins.Categories, 28)
	for label, key := range map[string]string{
		"Ж.К.\u00a0Люлин\u00a09": "lyulin9", "кв. Овча купел": "ovchakupel",
		"Village of German": "sgerman", "Zone B-5": "zonab5",
		"Люлин 1 - 2": "lyulin1_2", "Люлин 12": "lyulin12", "Centre": "tsentar",
	} {
		require.Equal(t, key, pinDistrictKey(label), label)
	}
	require.Empty(t, commercialPinReason("Center", 23.322, 42.693))
	require.Empty(t, commercialPinReason("", 23.322, 42.693))
	require.Equal(t, "Outside Sofia’s urban coverage", commercialPinReason("", 25, 43))
	require.Equal(t, "Outside the advertised neighborhood", commercialPinReason("Люлин 9", 23.302, 42.789))
	require.Equal(t, "Invalid portal coordinates", commercialPinReason("Бояна", math.NaN(), 42.7))
	require.Equal(t, "Invalid portal coordinates", commercialPinReason("Бояна", 23.3, math.Inf(1)))
}

func TestMarketAreaValidation(t *testing.T) {
	for _, shape := range []string{
		`[[23,42]]`, `[[23,42],[23,43]]`, `[[23,42],[23,42],[23,43]]`,
		`[[23,42],[23.25,42.25],[23.5,42.5]]`, `[[23,42],[23,43],[null,42]]`,
		`[[23,42],[23,43],[24,42,null]]`, `[[23,42],[23,43],[24,91]]`,
	} {
		_, err := marketParams(url.Values{"view": {"inventory"}, "polygon": {shape}}, false)
		require.Error(t, err, shape)
		_, err = marketParams(url.Values{"view": {"watchlist"}, "searches": {`[{"polygon":` + shape + `}]`}}, false)
		require.Error(t, err, shape)
	}
	for _, shape := range []string{`null`, `[]`, `[[23,42],[23,43],[24,42]]`, `[[23,42],[23,43],[24,42],[23,42]]`} {
		_, err := marketParams(url.Values{"view": {"watchlist"}, "searches": {`[{"polygon":` + shape + `}]`}}, false)
		require.NoError(t, err, shape)
	}
}

func TestCommercialPinViews(t *testing.T) {
	db := os.Getenv("RENTAL_TEST_DATABASE_URL")
	if db == "" {
		t.Skip("set RENTAL_TEST_DATABASE_URL for commercial pin views")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(db)
	require.NoError(t, err)
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	defer pool.Close()
	// One connection, only temporary objects. The same external ID occurs
	// on two portals and in both markets. ID 5 has an approved location
	// from a separate review, with no raw point on the offer.
	_, err = pool.Exec(ctx, `
 CREATE TEMP TABLE offers(source text,external_id text,current_observation int,property_group uuid,
   missing_count int DEFAULT 0, location geometry(Point,4326),lifecycle text DEFAULT 'active',
   first_seen timestamptz DEFAULT now(),last_seen timestamptz DEFAULT now(),PRIMARY KEY(source,external_id));
 CREATE TEMP VIEW located_offers AS SELECT source,external_id,current_observation,property_group,
   missing_count,coalesce(location,CASE WHEN external_id='5' THEN ST_Point(23.321,42.69,4326) END) AS location,
   lifecycle,first_seen,last_seen,CASE WHEN external_id='5' THEN 'approved' END AS location_rule FROM offers;
 CREATE TEMP TABLE offer_observations(id int PRIMARY KEY,fields jsonb,geo_source text,canonical_url text);
 CREATE TEMP TABLE offer_galleries(source text,external_id text,canonical_url text,image_urls jsonb,image_prefix text);
 CREATE TEMP TABLE sources(source text,last_successful_cursor timestamptz);
 CREATE TEMP TABLE ingestion_runs(source text,started_at timestamptz,status text,counts jsonb);
 CREATE TEMP TABLE rental_map(source text,external_id text,resolution jsonb);
 INSERT INTO rental_map VALUES
   ('address','1','{"status":"needs_review","revision":4,"shared":true,"lat":42.7,"candidates":[{"building_id":"a"}]}'),
   ('address','6','{"status":"unit_confirmed","building_id":"b","shared":true,"candidates":[{"building_id":"a"}]}');
 INSERT INTO offers(source,external_id,current_observation,location) VALUES
   ('address','1',1,ST_Point(23.302,42.789,4326)),('address_sale','1',1,ST_Point(23.302,42.789,4326)),
   ('imot','1',2,ST_Point(23.322,42.693,4326)),('address','3',3,NULL),
   ('address','4',4,ST_Point(23.302,42.789,4326)),('address','5',5,NULL),
   ('address','6',6,ST_Point(23.302,42.789,4326));
 INSERT INTO offer_observations(id,fields,geo_source) SELECT id,jsonb_build_object(
   'area_sqm',100,'price_eur',1800,'property_type',CASE WHEN id=4 THEN 'Studio' ELSE 'Магазин' END,
   'neighborhood',CASE WHEN id IN (1,4,6) THEN 'Люлин 9' ELSE 'Center' END),'listing_page'
 FROM generate_series(1,6) id;`)
	require.NoError(t, err)
	t.Setenv("CADASTRE_ENABLED", "1")
	type card struct {
		Source     string
		ID         int `json:"offer_id"`
		Lat, Lng   *float64
		HiddenPin  string
		Resolution map[string]any
	}
	type page struct {
		Active, Unplaced, Total int
		Offers                  []card
		Clusters                []struct{ Count int }
	}
	read := func(sale bool, query string) page {
		t.Helper()
		req := httptest.NewRequest("GET", "/listings?"+query, nil)
		res := httptest.NewRecorder()
		require.True(t, readMarketView(res, req, pool, zaptest.NewLogger(t), sale, 0))
		require.Equal(t, 200, res.Code, res.Body.String())
		var decoded page
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &decoded))
		return decoded
	}
	const box = "&bounds=22,42,25,43.5"
	raw := read(false, "view=viewport"+box)
	require.Equal(t, 6, raw.Active)
	require.Equal(t, 3, raw.Unplaced)
	require.Equal(t, 3, raw.Total) // the noncommercial point remains untouched
	viewport := read(false, "view=viewport&type=Shop&cluster=1"+box)
	require.Equal(t, 5, viewport.Active)
	require.Equal(t, 3, viewport.Unplaced)
	require.Equal(t, 2, viewport.Total)
	require.Len(t, viewport.Clusters, 1)
	require.Equal(t, 2, viewport.Clusters[0].Count)
	mapped := read(false, "view=inventory&type=Shop&location=mapped")
	require.Len(t, mapped.Offers, 2)
	require.Equal(t, 5, mapped.Offers[0].ID)
	require.Equal(t, "imot", mapped.Offers[1].Source)
	require.Equal(t, 23.322, *mapped.Offers[1].Lng)
	require.Empty(t, mapped.Offers[1].HiddenPin)
	unplaced := read(false, "view=no-pin&type=Shop&cadastre=1")
	require.Len(t, unplaced.Offers, 3)
	require.Equal(t, "Outside the advertised neighborhood", unplaced.Offers[0].HiddenPin)
	require.Nil(t, unplaced.Offers[0].Lat)
	require.Nil(t, unplaced.Offers[0].Lng)
	provisional := unplaced.Offers[0].Resolution
	require.Equal(t, "unlocated", provisional["status"])
	require.EqualValues(t, 4, provisional["revision"])
	require.Empty(t, provisional["candidates"])
	require.NotContains(t, provisional, "lat")
	require.Empty(t, unplaced.Offers[1].HiddenPin)
	confirmed := unplaced.Offers[2].Resolution
	require.Equal(t, "b", confirmed["building_id"])
	require.Equal(t, false, confirmed["shared"])
	require.Empty(t, confirmed["candidates"])
	// A saved area must close with a coordinate pair and match the direct
	// request, also when the raw point lies inside the supplied polygon.
	const polygon = `[[22,42],[25,42],[25,43.5],[22,43.5]]`
	inArea := read(false, "view=inventory&type=Shop&polygon="+url.QueryEscape(polygon))
	require.Equal(t, mapped.Offers, inArea.Offers)
	saved := read(false, "view=watchlist&type=Shop&searches="+url.QueryEscape(`[{"polygon":`+polygon+`}]`))
	require.Equal(t, mapped.Offers, saved.Offers)
	// Both valid points are on the top or right edge, which ST_Covers includes.
	const edge = `[[23.3,42.69],[23.322,42.69],[23.322,42.693],[23.3,42.693]]`
	covered := read(false, "view=watchlist&type=Shop&searches="+url.QueryEscape(`[{"polygon":`+edge+`}]`))
	require.Equal(t, mapped.Offers, covered.Offers)
	one := read(false, "view=inventory&type=Shop&location=unplaced&limit=1")
	require.Len(t, one.Offers, 1)
	require.Equal(t, unplaced.Offers[0].ID, one.Offers[0].ID)
	require.Len(t, read(true, "view=no-pin&type=Shop").Offers, 1)
	require.Empty(t, read(true, "view=inventory&type=Shop&location=mapped").Offers)
	// Legacy sale projections split lists in SQL as well.
	legacy := SaleOffers(pool, zaptest.NewLogger(t))
	for _, view := range []string{"map", "unplaced"} {
		res := httptest.NewRecorder()
		legacy(res, httptest.NewRequest("GET", "/listings?view="+view, nil))
		require.Equal(t, 200, res.Code, res.Body.String())
		var decoded page
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &decoded))
		if view == "map" {
			require.Equal(t, 1, decoded.Unplaced)
			require.Empty(t, decoded.Offers)
		} else {
			require.Len(t, decoded.Offers, 1)
			require.NotEmpty(t, decoded.Offers[0].HiddenPin)
			require.Nil(t, decoded.Offers[0].Lat)
			require.Nil(t, decoded.Offers[0].Lng)
		}
	}
	var retained int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(location) FROM offers").Scan(&retained))
	require.Equal(t, 5, retained)
	// A reviewed location still uses the card-level district screen.
	_, err = pool.Exec(ctx, `UPDATE offer_observations SET fields=fields||'{"neighborhood":"Люлин 9"}' WHERE id=5`)
	require.NoError(t, err)
	withheld := read(false, "view=inventory&type=Shop&location=mapped")
	require.Len(t, withheld.Offers, 1)
	require.Equal(t, "imot", withheld.Offers[0].Source)
	require.Len(t, read(false, "view=no-pin&type=Shop").Offers, 4)
}
