package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/neofyis/geopulse/internal/handler"
	"github.com/neofyis/geopulse/migrations"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../../testdata/address/" + name + ".jsonl")
	require.NoError(t, err)
	return data
}

func TestCoverSources(t *testing.T) {
	for _, tc := range []struct {
		rent, sale portal
		url        string
	}{
		{address, addressSale, "https://address.bg/storage/uploads/offers/101/101/370x200/1.jpg"},
		{bulgarian, bgSale, "https://static.bulgarianproperties.com/property-images/medium1/123.jpg"},
		{home2u, homeSale, "https://home2u.skyholding.media/2026/08/photo-1024x768.webp"},
		{imot, imotSale, "https://imotstatic1.focus.bg/imot/photosimotbg/1/764/1r179743250986764_a.jpg"},
	} {
		require.Equal(t, tc.url, tc.rent.cover(tc.url))
		require.Equal(t, tc.url, tc.sale.cover(tc.url))
		for _, invalid := range []string{"https://example.com/image.jpg", tc.url + "/../a.jpg", tc.url + ".html", tc.url + "?x=1"} {
			require.Empty(t, tc.rent.cover(invalid))
		}
	}
	require.Empty(t, address.cover("https://home2u.skyholding.media/2026/08/photo.jpg"))
}

func TestValidation(t *testing.T) {
	data := fixture(t, "baseline")
	s, err := address.parse(bytes.NewReader(data))
	require.NoError(t, err)
	require.Equal(t, 1, summary(s).Unplaced)
	for _, pair := range [][2]string{
		{"address-v1", "address-v2"}, {"l4451", "l4452"}, {"42.69", "23.3"}, {"address.bg/sofia", "evil.test/sofia"},
		{"104,", "101,"}, {"EUR", "USD"}, {"month", "year"}, {"64.25", "0.00"}, {`"price_eur": null,`, ""},
		{countsPattern, "[2, 1]"},
	} {
		_, err = address.parse(bytes.NewReader(bytes.Replace(data, []byte(pair[0]), []byte(pair[1]), 1)))
		require.Error(t, err, pair[0])
	}
	_, err = address.parse(bytes.NewReader(data[:len(data)-10]))
	require.Error(t, err)
	for _, args := range [][]string{{"collect"}, {"replay", "--live"}, {"replay", "--file", "x", "--apply"}} {
		require.Error(t, run(context.Background(), args))
	}
}

const countsPattern = "[2, 2]"

func TestPublication(t *testing.T) {
	raw := os.Getenv("INGEST_TEST_PORT")
	if raw == "" {
		t.Skip("set INGEST_TEST_PORT for marked disposable PostGIS")
	}
	port, err := strconv.ParseUint(raw, 10, 16)
	require.NoError(t, err)
	ctx := t.Context()
	db, err := connect(ctx, uint(port))
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close(ctx)) }()
	sql := func(q string) { t.Helper(); _, err := db.Exec(ctx, q); require.NoError(t, err) }
	check := func(q string) {
		t.Helper()
		var ok bool
		require.NoError(t, db.QueryRow(ctx, "SELECT "+q).Scan(&ok))
		require.True(t, ok, q)
	}
	schema := fmt.Sprintf("test_ingest_%d", time.Now().UnixNano())
	sql("CREATE SCHEMA " + schema)
	defer sql("DROP SCHEMA " + schema + " CASCADE")
	sql("SET search_path=" + schema + ",public")
	migrate := func(name, direction string) {
		b, e := migrations.FS.ReadFile(name + "." + direction + ".sql")
		require.NoError(t, e)
		sql(string(b))
	}
	migrate("000045_offer_ingestion", "up")
	load := func(data []byte) func() (*scan, error) {
		return func() (*scan, error) { return address.parse(bytes.NewReader(data)) }
	}
	publish := func(data []byte) counts {
		t.Helper()
		c, e := address.process(ctx, db, "replay", true, load(data))
		require.NoError(t, e)
		return c
	}
	first := fixture(t, "baseline")
	// Offer 102 gains a photo only. Only 101 should generate a change.
	const cover = "https://address.bg/storage/uploads/offers/102/102/370x200/1.jpg"
	const second = "https://address.bg/storage/uploads/offers/102/102/370x200/2.jpg"
	next := bytes.Replace(fixture(t, "changed"), []byte(`"offer_id": 102,`), []byte(`"offer_id": 102, "image_url":"`+cover+`","image_urls":["`+cover+`","https://example.org/a.jpg","`+second+`","`+second+`"],`), 1)
	// Exercise the HTTP simulator through the Python-to-Go boundary when configured.
	if python := os.Getenv("INGEST_TEST_PYTHON"); python != "" {
		cmd := exec.CommandContext(ctx, python, "-B", "-c", "from test_address import *; a.emit(simulate(pages(), []))")
		cmd.Dir = "../../scraper"
		first, err = cmd.Output()
		require.NoError(t, err)
	}
	preview, err := address.process(ctx, db, "replay", false, load(first))
	require.NoError(t, err)
	require.Equal(t, 4, preview.New)
	check("NOT EXISTS(SELECT FROM ingestion_runs)")
	require.Equal(t, 4, publish(first).New)
	sql(`CREATE TABLE adres_locations (offer_id bigint, url text, property_type text, neighborhood text,
 area_sqm numeric, price_eur numeric, floor int, scraped_at timestamptz);
 INSERT INTO adres_locations(offer_id,area_sqm,price_eur,scraped_at) VALUES
 (101,70,1000,'2026-03-01T10:00:00Z'),(999,20,500,'2026-03-01T10:00:00Z')`)
	migrate("000046_address_price_history", "up")
	check("(SELECT count(*)=6 FROM address_rent_history)")
	check("(SELECT count(*)=1 FROM address_rent_history WHERE offer_id=999 AND baseline)")
	require.Equal(t, "superseded", publish(first).Status)
	check("(SELECT count(*)=4 FROM offer_events)")
	check("(SELECT count(*)=1 AND min(external_id)='103' FROM unplaced_offers)")
	check("(SELECT ST_X(location)=23.32 AND ST_Y(location)=42.70 AND ST_SRID(location)=4326 FROM offers WHERE external_id='102')")
	other, err := connect(ctx, uint(port))
	require.NoError(t, err)
	defer func() { require.NoError(t, other.Close(ctx)) }()
	_, err = address.process(ctx, db, "collect", false, func() (*scan, error) {
		_, e := address.process(ctx, other, "replay", true, load(next))
		require.ErrorContains(t, e, "source busy")
		return load(next)()
	})
	require.NoError(t, err)

	// Fail after observations, projection and events have been written.
	sql(`CREATE FUNCTION refuse_publish() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN RAISE EXCEPTION 'injected failure'; END $$;
 CREATE TRIGGER reject_cursor BEFORE UPDATE ON sources FOR EACH ROW EXECUTE FUNCTION refuse_publish()`)
	_, err = address.process(ctx, db, "replay", true, load(next))
	require.ErrorContains(t, err, "injected failure")
	check("(SELECT count(*)=4 FROM offer_observations) AND (SELECT count(*)=4 FROM offer_events)")
	check("(SELECT last_successful_cursor='2026-04-03T10:00:00Z' FROM sources)")
	sql("DROP TRIGGER reject_cursor ON sources")
	require.Equal(t, 1, publish(next).Changed)
	_, err = address.process(ctx, db, "replay", true, load(fixture(t, "broken")))
	require.Error(t, err)
	require.Equal(t, "superseded", publish(first).Status)
	check("(SELECT count(*)=2 FROM ingestion_runs WHERE status='failed')")
	check("(SELECT count(*)=2 FROM ingestion_runs WHERE status='complete')")
	check("(SELECT count(*)=5 AND bool_and(delivery_state='suppressed') FROM offer_events)")
	check(`(SELECT old_values->>'price_eur'='880.75' AND new_values->>'price_eur'='900.00' FROM offer_events WHERE transition='price_changed')`)
	check("(SELECT count(*)=4 AND bool_and(first_seen='2026-04-03T10:00:00Z' AND last_seen='2026-04-04T10:00:00Z') FROM offers)")
	check("(SELECT last_successful_cursor='2026-04-04T10:00:00Z' FROM sources)")

	// Model further complete scans at known source times.
	later := func(hours, n int) (counts, error) {
		return address.process(ctx, db, "replay", true, func() (*scan, error) {
			s, e := load(next)()
			if e != nil {
				return nil, e
			}
			s.Observed = s.Observed.Add(time.Duration(hours) * time.Hour)
			s.Rows = s.Rows[:n]
			s.Total = n
			s.Pages = []int32{int32(n)}
			s.Last = 1
			return s, nil
		})
	}
	_, err = later(1, 2)
	require.ErrorContains(t, err, "count drop")
	check("(SELECT max(missing_count)=0 FROM offers)")
	for _, hour := range []int{2, 3, 4} {
		c, e := later(hour, 3)
		require.NoError(t, e)
		require.Zero(t, c.Withdrawn)
	}
	c, err := later(26, 3)
	require.NoError(t, err)
	require.Equal(t, 1, c.Withdrawn)
	c, err = later(27, 4)
	require.NoError(t, err)
	require.Equal(t, 1, c.Relisted)
	check("(SELECT count(*)=7 FROM offer_events)")
	check("(SELECT array_agg(price_eur ORDER BY observed_at)=ARRAY[1000,880.75,900]::numeric[] FROM address_rent_history WHERE offer_id=101)")
	check("(SELECT count(*)=7 FROM address_rent_history)")
	sql(`CREATE TABLE bgproperties_locations AS SELECT offer_id AS property_id, url, property_type, neighborhood, area_sqm, price_eur, floor, scraped_at FROM adres_locations WHERE false;
 INSERT INTO bgproperties_locations(property_id,url,area_sqm,price_eur,scraped_at)
 VALUES (101,'https://www.bulgarianproperties.com/Shops_in_Bulgaria/AD101BG_Shop_for_rent_in_Sofia.html',45.50,800,'2026-03-01T10:00:00Z')`)
	migrate("000047_bgproperties_ingestion", "up")
	bg, err := os.ReadFile("../../testdata/bgproperties.jsonl")
	require.NoError(t, err)
	_, err = address.parse(bytes.NewReader(bg))
	require.Error(t, err)
	importBG := func(data []byte) (counts, error) {
		return bulgarian.process(ctx, db, "replay", true, func() (*scan, error) { return bulgarian.parse(bytes.NewReader(data)) })
	}
	countsBG, err := importBG(bg)
	require.NoError(t, err)
	require.Equal(t, 3, countsBG.New)
	require.Equal(t, 2, countsBG.Unplaced)
	countsBG, err = importBG(bg)
	require.NoError(t, err)
	require.Equal(t, "superseded", countsBG.Status)
	_, err = importBG(bytes.ReplaceAll(bg, []byte("AD101"), []byte("AD666")))
	require.Error(t, err)
	update := bytes.ReplaceAll(bg, []byte("2026-04-04"), []byte("2026-04-05"))
	countsBG, err = importBG(bytes.ReplaceAll(update, []byte("1200.00"), []byte("1100.00")))
	require.NoError(t, err)
	require.Equal(t, 1, countsBG.Changed)
	check("(SELECT count(*)=2 FROM offers WHERE external_id='101')")
	check("(SELECT count(*)=4 AND max(missing_count)=0 FROM offers WHERE source='address')")
	check("(SELECT array_agg(price_eur ORDER BY observed_at)=ARRAY[800,1200,1100]::numeric[] FROM rental_history WHERE source='bgproperties' AND offer_id=101)")
	check("(SELECT count(*)=7 FROM rental_history WHERE source='address')")
	check("(SELECT bool_and(price_per_sqm IS NULL) FROM rental_history WHERE source='bgproperties' AND offer_id=102)")
	// The listing handlers read located_offers and the gallery preview even
	// when there are no reviewed points or photos in the fixture.
	sql("CREATE TABLE sofiaplan_neighborhoods(properties jsonb,geom geometry)")
	migrate("000048_cadastre", "up")
	migrate("000049_cadastre_floors", "up")
	migrate("000050_rental_matches", "up")
	migrate("000051_cadastre_search", "up")
	migrate("000053_apartment_sales", "up")
	migrate("000054_imoti", "up")
	migrate("000055_imot", "up")
	migrate("000056_market_reads", "up")
	migrate("000058_city_houses", "up")
	migrate("000059_offer_galleries", "up")
	migrate("000060_gallery_prefix", "up")
	migrate("000061_listing_locations", "up")
	migrate("000062_scan_reused_observations", "up")
	migrate("000072_commercial_evidence", "up")
	for _, p := range []portal{imoti, imotiSale} {
		path, kind, transaction, period, history := "наеми/офис", "Офис", "rent", "month", "rental_history"
		if p.sale() {
			path, kind, transaction, period, history = "продажби/къща", "Къща", "sale", "total", "sale_history"
		}
		data := fmt.Sprintf(`{"version":"%s","search":"%s","pages":[0,1],"last_page":2,"total":1,"observed_at":"2026-04-06T10:00:00Z"}
{"offer_id":901,"url":"https://imoti.bg/%s/софия/център-901.htm","property_type":"%s","neighborhood":"Център","area_sqm":"85.00","price_eur":"150000.00","lat":null,"lng":null,"geo_source":"none","floor":2,"scraped_at":"2026-04-06T10:00:00Z","transaction":"%s","period":"%s","currency":"EUR","vat":"unknown"}`, p.version, p.search, path, kind, transaction, period)
		_, err = p.process(ctx, db, "replay", true, func() (*scan, error) { return p.parse(bytes.NewBufferString(data)) })
		require.NoError(t, err)
		check("(SELECT count(*)=1 FROM " + history + " WHERE source='" + p.key + "' AND offer_id=901)")
		_, err = p.parse(bytes.NewBufferString(strings.Replace(data, "901.htm", "902.htm", 1)))
		require.Error(t, err)
	}
	for _, price := range []string{"220000.00", "205000.00"} {
		day := "06"
		if price == "205000.00" {
			day = "07"
		}
		sale := fmt.Sprintf(`{"version":"address_sale-v1","search":"%s","pages":[1],"last_page":1,"total":1,"observed_at":"2026-04-%sT10:00:00Z"}
{"offer_id":101,"image_url":"https://address.bg/storage/uploads/offers/101/101/370x200/1.jpg","url":"https://address.bg/test-offer101","property_type":"Двустаен апартамент","neighborhood":null,"area_sqm":"80.00","price_eur":"%s","lat":null,"lng":null,"geo_source":"none","floor":null,"scraped_at":"2026-04-%sT10:00:00Z","transaction":"sale","period":"total","currency":"EUR","vat":"unknown"}`, addressSale.search, day, price, day)
		_, err = addressSale.process(ctx, db, "replay", true, func() (*scan, error) { return addressSale.parse(bytes.NewBufferString(sale)) })
		require.NoError(t, err)
		_, err = addressSale.parse(bytes.NewReader(bytes.ReplaceAll([]byte(sale), []byte(`"period":"total"`), []byte(`"period":"month"`))))
		require.Error(t, err)
	}
	check("(SELECT array_agg(price_eur ORDER BY observed_at)=ARRAY[220000,205000]::numeric[] FROM sale_history WHERE offer_id=101)")
	check("(SELECT count(*)=7 FROM rental_history WHERE source='address')")
	check("(SELECT count(*)=3 FROM offers WHERE external_id='101')")
	cfg, err := pgxpool.ParseConfig(db.Config().ConnString())
	require.NoError(t, err)
	cfg.ConnConfig.RuntimeParams["search_path"] = schema + ",public"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	defer pool.Close()
	for _, api := range []struct {
		path  string
		id    int
		photo string
		serve http.HandlerFunc
	}{
		{"/api/rental-offers", 102, cover, handler.RentalOffers(pool, zap.NewNop(), false)},
		{"/api/sale-offers", 101, "https://address.bg/storage/uploads/offers/101/101/370x200/1.jpg", handler.SaleOffers(pool, zap.NewNop())},
	} {
		res := httptest.NewRecorder()
		api.serve(res, httptest.NewRequest("GET", api.path+"?activity=1", nil))
		require.Equal(t, 200, res.Code)
		var body struct {
			Offers []struct {
				Source string
				ID     int      `json:"offer_id"`
				Image  string   `json:"image_url"`
				Images []string `json:"image_urls"`
			}
		}
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &body))
		photos := map[int]string{}
		for _, offer := range body.Offers {
			if offer.Source == "address" && offer.Image != "" {
				photos[offer.ID] = offer.Image
				if offer.ID == 102 {
					require.Equal(t, []string{cover, second}, offer.Images)
				}
			}
		}
		require.Equal(t, map[int]string{api.id: api.photo}, photos)
	}
	sql("UPDATE offers SET property_group='00000000-0000-0000-0000-000000000001' WHERE source IN ('address_sale','imoti_sale')")
	res := httptest.NewRecorder()
	handler.SaleOffers(pool, zap.NewNop())(res, httptest.NewRequest("GET", "/api/sale-offers?activity=1", nil))
	require.Equal(t, 200, res.Code)
	var grouped struct {
		Offers []struct {
			Other []struct{ Source string } `json:"other_listings"`
		}
	}
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &grouped))
	require.Len(t, grouped.Offers, 1)
	require.Len(t, grouped.Offers[0].Other, 1)
	require.Equal(t, "imoti", grouped.Offers[0].Other[0].Source)
	for _, p := range []portal{imot, imotSale} {
		suffix, transaction, period, history := "2d179743250986764-dava-pod-naem-ofis", "rent", "month", "rental_history"
		if p.sale() {
			suffix, transaction, period, history = "1r179743250986764-prodava-partsel", "sale", "total", "sale_history"
		}
		data := fmt.Sprintf(`{"version":"%s","search":"%s","pages":[1],"last_page":1,"total":1,"observed_at":"2026-04-06T10:00:00Z"}
{"offer_id":179743250986764,"url":"https://www.imot.bg/obiava-%s-grad-sofiya-moderno-predgradie","property_type":"Property","neighborhood":"Модерно предградие","area_sqm":"286.00","price_eur":"49990.00","lat":null,"lng":null,"geo_source":"none","floor":null,"scraped_at":"2026-04-06T10:00:00Z","transaction":"%s","period":"%s","currency":"EUR","vat":"excluded"}`, p.version, p.search, suffix, transaction, period)
		link := "https://www.imot.bg/obiava-" + strings.Replace(suffix, "764", "765", 1) + "-grad-sofiya-moderno-predgradie"
		data = strings.Replace(data, `"offer_id":`, `"reposts":["`+link+`"],"offer_id":`, 1)
		_, err = p.parse(bytes.NewBufferString(strings.Replace(data, link, "https://evil.test/repost", 1)))
		require.Error(t, err)
		usd := strings.Replace(data, `"currency":"EUR"`, `"currency":"USD","price_usd":"140000.00"`, 1)
		_, err = p.parse(bytes.NewBufferString(usd))
		require.Error(t, err)
		usd = strings.Replace(usd, `"price_eur":"49990.00"`, `"price_eur":null`, 1)
		_, err = p.parse(bytes.NewBufferString(usd))
		require.NoError(t, err)
		_, err = p.process(ctx, db, "replay", true, func() (*scan, error) { return p.parse(bytes.NewBufferString(data)) })
		require.NoError(t, err)
		check("(SELECT count(*)=1 FROM " + history + " WHERE source='" + p.key + "' AND offer_id=179743250986764)")
		nextData := strings.ReplaceAll(data, "2026-04-06", "2026-04-07")
		_, err = p.process(ctx, db, "replay", true, func() (*scan, error) { return p.parse(bytes.NewBufferString(nextData)) })
		require.NoError(t, err)
		check("(SELECT count(*)=1 FROM offer_observations WHERE source='" + p.key + "')")
		check("(SELECT last_seen='2026-04-07T10:00:00Z' FROM offers WHERE source='" + p.key + "')")
		check(`(SELECT m.observation_ids=ARRAY[o.current_observation] FROM offers o
		 JOIN scan_reused_observations m ON m.run_id=o.last_complete_run WHERE o.source='` + p.key + `')`)
		for _, bad := range []string{"www.imoti.bg/obiava-", "www.imot.bg/obiava-0"} {
			_, err = p.parse(bytes.NewBufferString(strings.Replace(data, "www.imot.bg/obiava-", bad, 1)))
			require.Error(t, err)
		}
		_, err = p.parse(bytes.NewBufferString(strings.Replace(data, "179743250986764", "179743250986765", 1)))
		require.Error(t, err)
	}
	check("(SELECT count(*)=2 FROM scan_reused_observations)")
	// The map keeps geolocated cards and their related listings. The full
	// endpoint still includes unplaced and withdrawn properties with history.
	sql("UPDATE offers SET location=ST_SetSRID(ST_MakePoint(23.32, 42.69),4326) WHERE source='address_sale'")
	sql("UPDATE offers SET lifecycle='withdrawn', location=ST_SetSRID(ST_MakePoint(23.35, 42.68),4326) WHERE source='imot_sale'")
	sql("UPDATE offers SET property_group=NULL WHERE source='imoti_sale'")
	saleHandler := handler.SaleOffers(pool, zap.NewNop())
	saleResponse := func(query, wantView string) map[string]any {
		t.Helper()
		res := httptest.NewRecorder()
		saleHandler(res, httptest.NewRequest(http.MethodGet, "/api/sale-offers"+query, nil))
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		require.Equal(t, wantView, res.Header().Get("X-Sale-Offers-View"))
		var payload map[string]any
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &payload))
		return payload
	}
	bounded := func(query, view string) map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		saleHandler(w, httptest.NewRequest(http.MethodGet, "/api/sale-offers?view="+view+query, nil))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.Equal(t, view, w.Header().Get("X-Market-View"))
		var result map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		return result
	}
	migrate("000057_oblast_sales", "up")
	for i, tc := range []struct {
		p          portal
		name, kind string
	}{
		{addressOblast, "Костинброд", "Къща/Вила"},
		{bgOblast, "Kostinbrod", "Regulated plot"},
		{imotOblast, "гр. Костинброд", "Парцел/Терен"},
		{imotiOblast, "гр.Костинброд", "Вила"},
		{homeOblast, "city Kostinbrod", "Къща"},
	} {
		now := time.Now().UTC().Truncate(time.Microsecond)
		o := observation{ID: int64(100 + i), Kind: tc.kind, District: &tc.name, Area: "100.00", URL: "https://example.com", Geo: "none", Transaction: "sale", Period: "total", Currency: "EUR", VAT: "unknown"}
		if i == 0 {
			lat, lng := 42.81, 23.21
			o.Lat, o.Lng, o.Geo = &lat, &lng, "search_api"
		}
		// Lower one house and one plot by 10%. Only the house belongs in
		// the regional house feed, even when both ads share a settlement.
		collect := func(at time.Time, price string) {
			t.Helper()
			o.Price = &price
			_, err := tc.p.process(ctx, db, "collect", true, func() (*scan, error) {
				return &scan{manifest: manifest{Total: 1, Last: 1, Pages: []int32{1}, Observed: at}, Rows: []observation{o}}, nil
			})
			require.NoError(t, err)
		}
		if tc.p == addressOblast || tc.p == bgOblast {
			collect(now.Add(-24*time.Hour), "200000.00")
		}
		collect(now, "180000.00")
	}
	regional := "&region=oblast&settlement=Kostinbrod"
	for _, kind := range []string{"Houses", "Къща", "Къща/Вила", "House", "Villa", "къща", "HOUSE"} {
		require.Len(t, bounded(regional+"&type="+kind, "inventory")["offers"], 3)
	}
	require.Len(t, bounded("&type=Houses&source=imoti", "inventory")["offers"], 1)
	require.Len(t, bounded("&query=къща&source=imoti", "inventory")["offers"], 1)
	regionPage := bounded(regional+"&limit=2", "inventory")
	require.Len(t, regionPage["offers"], 2)
	regionCursor := regionPage["next_offer"].(map[string]any)
	require.Len(t, bounded(regional+"&after_source="+regionCursor["after_source"].(string)+"&after_offer="+regionCursor["after_offer"].(string), "inventory")["offers"], 3)
	regionView := bounded(regional+"&bounds=22,42,25,44", "viewport")
	require.EqualValues(t, 5, regionView["active"])
	require.EqualValues(t, 4, regionView["unplaced"])
	require.Len(t, regionView["offers"], 1)
	require.Len(t, bounded(regional+"&type=Land", "no-pin")["offers"], 2)
	require.Len(t, bounded(regional+"&source=imot", "inventory")["offers"], 1)
	require.Len(t, bounded("&region=oblast&settlement=Samokov&bounds=22,42,25,44", "viewport")["offers"], 0)
	require.Len(t, bounded("&region=oblast&offer_source=address&offer=100", "detail")["offers"], 1)
	require.Len(t, bounded("&region=oblast", "facets")["areas"], 1)
	houses := regional + "&type=Houses"
	regionSummary := bounded(houses, "summary")
	require.EqualValues(t, 3, regionSummary["active"])
	require.EqualValues(t, 1, regionSummary["counts"].(map[string]any)["cut"])
	require.Len(t, bounded(regional+"&kind=cut", "activity")["events"], 2)
	require.Empty(t, bounded(houses+"&kind=cut&percent=11", "activity")["events"])
	require.Empty(t, bounded("&region=oblast&settlement=Svoge&type=Houses&kind=cut", "activity")["events"])
	houseCuts := bounded(houses+"&kind=cut&percent=10", "activity")["events"].([]any)
	require.Len(t, houseCuts, 1)
	require.EqualValues(t, 100, houseCuts[0].(map[string]any)["offer_id"])
	house := bounded(houses+"&offer_source=address&offer=100", "detail")["offers"].([]any)[0].(map[string]any)
	require.EqualValues(t, 1, house["asking"].(map[string]any)["cuts"])
	houseStats := bounded(houses+"&part=overview", "analytics")
	require.EqualValues(t, 1, houseStats["reduced_listings"])
	require.EqualValues(t, 3, houseStats["pricing"].(map[string]any)["priced"])
	require.Len(t, houseStats["reductions"], 1)
	require.EqualValues(t, -10, houseStats["reductions"].([]any)[0].(map[string]any)["largest"])
	require.Equal(t, houseStats["daily"], bounded(houses+"&part=comparison", "analytics")["daily"])
	houseHistory := bounded(houses+"&source=address", "analytics-history")["history"].([]any)
	require.NotEmpty(t, houseHistory)
	require.EqualValues(t, 1, houseHistory[len(houseHistory)-1].(map[string]any)["active"])
	regionWatch := httptest.NewRecorder()
	saleHandler(regionWatch, httptest.NewRequest(http.MethodPost, "/api/sale-offers",
		strings.NewReader(`{"view":"watchlist","region":"oblast","type":"Houses","searches":"[{\"district\":\"Kostinbrod\",\"source\":\"address\"}]"}`)))
	require.Equal(t, http.StatusOK, regionWatch.Code, regionWatch.Body.String())
	var watched struct {
		Offers []struct {
			ID int `json:"offer_id"`
		}
	}
	require.NoError(t, json.Unmarshal(regionWatch.Body.Bytes(), &watched))
	require.Len(t, watched.Offers, 1)
	require.Equal(t, 100, watched.Offers[0].ID)
	_, interrupted := addressSale.process(ctx, db, "collect", true, func() (*scan, error) {
		addressSale.progress(ctx, db, "scan-progress pages 300 305")
		progress := bounded("", "version")["scan_progress"].(map[string]any)
		require.EqualValues(t, 300, progress["address"].(map[string]any)["done"])
		return nil, fmt.Errorf("simulated interruption")
	})
	require.Error(t, interrupted)
	require.Empty(t, bounded("", "version")["scan_progress"])
	// The production monitor shows only complete collection runs.
	sql("UPDATE ingestion_runs SET mode='collect' WHERE source LIKE '%_sale' AND status='complete'")
	// April 7 reused the April 6 observation. The later withdrawal must not
	// change either day's membership or the matched price denominator.
	const imotWindow = "&source=imot&from=2026-04-05T21:00:00Z&through=2026-04-07T21:00:00Z"
	history := bounded(imotWindow, "analytics-history")["history"].([]any)
	require.Len(t, history, 2)
	for i, raw := range history {
		day := raw.(map[string]any)
		require.Nil(t, day["gap"])
		require.EqualValues(t, 1, day["active"])
		require.EqualValues(t, i, day["reused"])
	}
	imotTrends := bounded(imotWindow+"&part=trends", "analytics")["trends"].([]any)
	require.Len(t, imotTrends, 1)
	imotDistricts := imotTrends[0].(map[string]any)["districts"].([]any)
	require.Len(t, imotDistricts, 1)
	require.EqualValues(t, 1, imotDistricts[0].(map[string]any)["sample"])
	require.EqualValues(t, 0, imotDistricts[0].(map[string]any)["median_net"])
	sql(`INSERT INTO offer_events(observation_id,run_id,transition,old_values,new_values)
	     SELECT e.observation_id,e.run_id,'terms_changed',e.old_values,e.new_values
	     FROM offer_events e JOIN ingestion_runs r ON r.id=e.run_id
	     WHERE r.source='address_sale' AND e.transition='price_changed' LIMIT 1`)
	summary := bounded("", "summary")
	require.EqualValues(t, 2, summary["active"])
	require.EqualValues(t, 1, summary["unplaced"])
	require.Len(t, summary["events"], 2)
	require.NotContains(t, summary["counts"], "new")
	require.EqualValues(t, 1, summary["counts"].(map[string]any)["cut"])
	require.NotContains(t, summary, "areas")
	require.NotEmpty(t, bounded("", "facets")["types"])
	require.Contains(t, bounded("", "areas"), "areas")
	firstPage := bounded("&limit=1", "activity")
	cursor := firstPage["next_event"].(map[string]any)
	secondPage := bounded("&limit=1&after_id="+cursor["after_id"].(string)+"&after_time="+url.QueryEscape(cursor["after_time"].(string)), "activity")
	require.NotEqual(t, firstPage["events"], secondPage["events"])
	require.Len(t, bounded("&bounds=23.31,42.68,23.33,42.70", "viewport")["offers"], 1)
	require.Len(t, bounded("", "no-pin")["offers"], 1)
	require.Len(t, bounded("", "archive")["offers"], 1)
	require.Len(t, bounded("&offer_source=address&offer=101", "detail")["offers"], 1)
	analytics := bounded("", "analytics")
	require.Contains(t, analytics, "pricing")
	require.NotEmpty(t, analytics["scan_days"])
	initialScans := 0
	for _, scan := range analytics["scans"].([]any) {
		if scan.(map[string]any)["baseline"] == true {
			initialScans++
		}
	}
	require.Equal(t, 3, initialScans)
	require.NotEmpty(t, bounded("", "version")["version"])
	cluster := bounded("&bounds=23.31,42.68,23.33,42.70&cluster=1", "viewport")
	require.Empty(t, cluster["offers"])
	require.Len(t, cluster["clusters"], 1)
	watchResponse := httptest.NewRecorder()
	saleHandler(watchResponse, httptest.NewRequest(http.MethodPost, "/api/sale-offers",
		strings.NewReader(`{"view":"watchlist","stars":"[\"address:101\"]"}`)))
	require.Equal(t, http.StatusOK, watchResponse.Code, watchResponse.Body.String())
	require.Contains(t, watchResponse.Body.String(), `"offer_id": 101`)
	require.NotContains(t, watchResponse.Body.String(), `"offer_id": 901`)
	invalid := httptest.NewRecorder()
	saleHandler(invalid, httptest.NewRequest(http.MethodGet, "/api/sale-offers?view=inventory&limit=1000", nil))
	require.Equal(t, http.StatusBadRequest, invalid.Code)

	rentArchive := httptest.NewRecorder()
	handler.RentalOffers(pool, zap.NewNop(), false)(rentArchive,
		httptest.NewRequest(http.MethodGet, "/api/rental-offers?view=archive", nil))
	require.Equal(t, http.StatusOK, rentArchive.Code, rentArchive.Body.String())
	require.Contains(t, rentArchive.Body.String(), `"offer_id": 999`)
	rentDetail := httptest.NewRecorder()
	handler.RentalOffers(pool, zap.NewNop(), false)(rentDetail,
		httptest.NewRequest(http.MethodGet, "/api/rental-offers?view=detail&offer_source=address&offer=999", nil))
	require.Equal(t, http.StatusOK, rentDetail.Code, rentDetail.Body.String())
	require.Contains(t, rentDetail.Body.String(), `"baseline": true`)

	fullSale := saleResponse("", "")
	mapSale := saleResponse("?view=map", "map")
	require.Len(t, fullSale["archive"], 1)
	require.Empty(t, mapSale["archive"])
	require.EqualValues(t, 1, mapSale["unplaced"])
	unplacedSale := saleResponse("?view=unplaced", "unplaced")
	unplacedOffers := unplacedSale["offers"].([]any)
	require.Len(t, unplacedOffers, 1)
	require.Empty(t, unplacedSale["archive"])
	require.Equal(t, fullSale["clocks"], mapSale["clocks"])
	require.Equal(t, fullSale["scan_status"], mapSale["scan_status"])
	require.Equal(t, fullSale["observed_at"], mapSale["observed_at"])
	offers := fullSale["offers"].([]any)
	require.Len(t, offers, 2)
	mapOffers := mapSale["offers"].([]any)
	require.Len(t, mapOffers, 1)
	for _, raw := range offers {
		offer := raw.(map[string]any)
		if offer["source"] == "imoti" {
			require.Nil(t, offer["lat"])
			require.Len(t, offer["history"], 1)
			offer["history"] = []any{}
			require.Equal(t, offer, unplacedOffers[0])
			continue
		}
		require.Equal(t, "address", offer["source"])
		require.Len(t, offer["history"], 2)
		offer["history"] = []any{}
		require.Equal(t, offer, mapOffers[0])
	}
	// A geolocated group still returns other portal links, even if they have no pin.
	sql("UPDATE offers SET property_group='00000000-0000-0000-0000-000000000001' WHERE source='imoti_sale'")
	groupedMap := saleResponse("?view=map", "map")
	require.EqualValues(t, 0, groupedMap["unplaced"])
	related := groupedMap["offers"].([]any)[0].(map[string]any)["other_listings"].([]any)
	require.Len(t, related, 1)
	require.Equal(t, "imoti", related[0].(map[string]any)["source"])
	// Inventory still counts a single property, but each ad has its own history.
	require.Len(t, bounded("", "inventory")["offers"], 1)
	secondary := bounded("&offer_source=imoti&offer=901", "detail")["offers"].([]any)
	require.Len(t, secondary, 1)
	ad := secondary[0].(map[string]any)
	require.Equal(t, "imoti", ad["source"])
	require.EqualValues(t, 901, ad["offer_id"])
	require.Len(t, ad["history"], 1)
	require.EqualValues(t, 150000, ad["history"].([]any)[0].(map[string]any)["price_eur"])
	require.Equal(t, "address", ad["other_listings"].([]any)[0].(map[string]any)["source"])
	require.Contains(t, saleResponse("?view=map&activity=1", ""), "events")
	// A missed scan promotes the cheaper ad without changing either portal's ask.
	sql("UPDATE offers SET missing_count=1 WHERE source='address_sale' AND external_id='101'")
	promoted := bounded("", "inventory")["offers"].([]any)
	require.Len(t, promoted, 1)
	require.Equal(t, "imoti", promoted[0].(map[string]any)["source"])
	require.EqualValues(t, 150000, promoted[0].(map[string]any)["price_eur"])
	switched := bounded("&kind=cut", "summary")
	require.EqualValues(t, 1, switched["active"])
	require.Empty(t, switched["events"])
	require.NotContains(t, switched["counts"], "cut")

	sql("UPDATE offers SET missing_count=0 WHERE source='address_sale' AND external_id='101'")
	restored := bounded("&kind=cut", "summary")
	require.EqualValues(t, 1, restored["active"])
	require.EqualValues(t, 1, restored["counts"].(map[string]any)["cut"])
	require.Len(t, restored["events"], 1)
	cut := restored["events"].([]any)[0].(map[string]any)
	require.Equal(t, "address", cut["source"])
	require.EqualValues(t, 101, cut["offer_id"])
	require.Equal(t, "220000.00", cut["before"].(map[string]any)["price_eur"])
	require.Equal(t, "205000.00", cut["after"].(map[string]any)["price_eur"])

	// Independent historical sales, including one reversal, an unchanged ad,
	// a relisting, changed and missing areas, and a district with a lasting reduction.
	sql(`INSERT INTO ingestion_runs(source,scope_hash,mode,parser_version,status,observed_at,counts)
 SELECT 'address_sale','trend-fixture','collect','test','complete',d,'{"total":6}'
 FROM unnest(ARRAY['2026-04-30 22:00Z','2026-05-02 10:00Z','2026-05-04 10:00Z']::timestamptz[]) AS d;
 INSERT INTO offer_observations(run_id,source,external_id,observed_at,canonical_url,fields,content_hash,geo_source,quality)
 SELECT r.run,r.source,id::text,r.observed_at,'https://example.test',
    jsonb_build_object('neighborhood',CASE WHEN id=5 THEN 'East' ELSE 'West' END,
      'area_sqm',CASE WHEN id=6 THEN '' WHEN id=4 AND day=4 THEN '90' ELSE '80' END,
      'price_eur',CASE WHEN id=1 AND day=2 OR id=5 AND day=4 THEN 900 ELSE 1000 END,
      'period','total','transaction','sale','currency','EUR'),'test','none','unknown'
 FROM (SELECT id AS run,source,observed_at,extract(day FROM observed_at AT TIME ZONE 'Europe/Sofia') AS day
       FROM ingestion_runs WHERE scope_hash='trend-fixture') r CROSS JOIN generate_series(1,6) AS id;
 INSERT INTO offer_events(observation_id,run_id,transition,old_values,new_values)
 SELECT id,run_id,CASE WHEN external_id='3' THEN 'relisted' ELSE 'price_changed' END,previous,fields
 FROM (SELECT *,lag(fields) OVER (PARTITION BY external_id ORDER BY observed_at) AS previous
       FROM offer_observations WHERE content_hash='test' AND source='address_sale') o
 WHERE previous IS NOT NULL AND (previous->>'price_eur'<>fields->>'price_eur' OR external_id='3')`)
	const dates = "&source=address&from=2026-04-30T21:00:00Z&through=2026-05-04T21:00:00Z"
	trend := func(q string) map[string]any {
		t.Helper()
		rows := bounded(q, "analytics")["trends"].([]any)
		require.Len(t, rows, 1)
		return rows[0].(map[string]any)
	}
	sample := trend(dates)
	require.Nil(t, sample["gap"])
	require.Equal(t, "2026-05-01", sample["first_day"])
	require.Equal(t, "2026-05-04", sample["last_day"])
	require.EqualValues(t, 1, sample["missing_days"])
	districts := sample["districts"].([]any)
	require.Len(t, districts, 2)
	west := districts[0].(map[string]any)
	require.Equal(t, "West", west["district"])
	require.EqualValues(t, 2, west["sample"])
	require.EqualValues(t, 1, west["cuts"])
	require.EqualValues(t, 1, west["rises"])
	require.EqualValues(t, 0, west["median_net"])
	require.EqualValues(t, -10, districts[1].(map[string]any)["median_net"])
	require.Len(t, trend(dates + "&district=East")["districts"], 1)
	require.Equal(t, "missing", trend(strings.Replace(dates, "05-04", "05-03", 1))["gap"])
	require.Equal(t, "single", trend(strings.Replace(dates, "05-04", "05-01", 1))["gap"])
	sql(`UPDATE ingestion_runs SET counts='{"total":7}' WHERE scope_hash='trend-fixture'`)
	require.Equal(t, "sparse", trend(dates)["gap"])
	require.Empty(t, trend(dates)["districts"])
	sql(`UPDATE ingestion_runs SET counts='{"total":6}', scope_hash='different-scope'
      WHERE scope_hash='trend-fixture' AND observed_at>'2026-05-03'`)
	require.Equal(t, "scope", trend(dates)["gap"])
	t.Setenv("CADASTRE_ENABLED", "1")
	sql(`INSERT INTO cadastre_datasets VALUES ('v','test',current_date);
 INSERT INTO cadastre_current(dataset_id) VALUES ('v');
 INSERT INTO cadastre_buildings(dataset_id,building_id,geom) VALUES
 ('v','1.2.3.4',ST_Multi(ST_MakeEnvelope(23.3,42.7,23.301,42.701,4326)));
 WITH fixture AS (
   INSERT INTO ingestion_runs(source,scope_hash,mode,parser_version,status,observed_at,counts)
   VALUES ('address_sale','comparison','collect','test','complete',now(),'{"total":18}') RETURNING *
 ), observations AS (
   INSERT INTO offer_observations(run_id,source,external_id,observed_at,canonical_url,fields,content_hash,geo_source,quality)
   SELECT r.id,r.source,n::text,r.observed_at,'https://address.bg/offer'||n,jsonb_build_object(
      'currency','EUR','transaction','sale','period','total',
      'neighborhood',CASE WHEN n=8812 THEN 'West' ELSE 'East' END,
      'property_type',CASE WHEN n=8800 THEN 'Четиристаен апартамент' WHEN n=8813 THEN 'Office' ELSE '3-bedroom apartment' END,
      'area_sqm',CASE WHEN n=8810 THEN 120 ELSE 100 END,
      'price_eur',CASE WHEN n=8810 THEN 420000 WHEN n=8803 THEN 50000 ELSE 100000 END,
      'price_from',n=8814,'vat',CASE WHEN n=8815 THEN 'excluded' ELSE 'unknown' END),
      'test','none','unknown'
   FROM fixture r CROSS JOIN generate_series(8800,8817) n RETURNING *
 )
 INSERT INTO offers(source,external_id,first_seen,last_seen,last_changed,last_complete_run,lifecycle,current_observation,
   location,missing_count,property_group)
 SELECT source,external_id,observed_at,observed_at,observed_at,run_id,'active',id,
    CASE WHEN external_id IN ('8800','8801') THEN ST_SetSRID(ST_Point(23.3005,42.7005),4326) END,
    CASE WHEN external_id='8811' THEN 1 ELSE 0 END,
    CASE WHEN external_id IN ('8800','8816','8817') THEN '00000000-0000-0000-0000-000000000003'::uuid END
 FROM observations;
 -- Neighborhood prices require the latest complete scan and comparable terms.
 UPDATE sources SET last_successful_cursor=now() WHERE source='address_sale'`)
	const subject = "&offer_source=address&offer=8800"
	comparison := bounded(subject+"&band=20&limit=3", "comparables")
	require.Len(t, comparison["offers"], 3)
	secondaryStats := bounded("&offer_source=address&offer=8816", "comparables")["comparison"].(map[string]any)
	require.EqualValues(t, 10, secondaryStats["sample"])
	stats := comparison["comparison"].(map[string]any)
	require.EqualValues(t, 10, stats["sample"])
	require.EqualValues(t, 1000, stats["median"])
	require.Equal(t, "3-bedroom apartment", stats["category"])
	require.NotEmpty(t, stats["latest"])
	nextPage := comparison["next_offer"].(map[string]any)
	pageTwo := bounded(subject+"&after_source="+nextPage["after_source"].(string)+"&after_offer="+nextPage["after_offer"].(string), "comparables")
	require.Len(t, pageTwo["offers"], 7)
	small := bounded(subject+"&band=10", "comparables")["comparison"].(map[string]any)
	require.EqualValues(t, 9, small["sample"])
	require.Nil(t, small["median"])
	filteredPeers := bounded(subject+"&source=imoti", "comparables")
	require.Empty(t, filteredPeers["offers"])
	require.EqualValues(t, 0, filteredPeers["comparison"].(map[string]any)["sample"])
	require.Nil(t, bounded(subject, "detail")["offers"].([]any)[0].(map[string]any)["resolution"])
	resolution := func(id string) map[string]any {
		return bounded("&offer_source=address&offer="+id+"&cadastre=1", "detail")["offers"].([]any)[0].(map[string]any)["resolution"].(map[string]any)
	}
	hit := resolution("8800")
	require.Equal(t, "needs_review", hit["status"])
	require.True(t, hit["shared"].(bool))
	require.Len(t, hit["candidates"], 1)
	require.Len(t, hit["fingerprint"], 64)
	require.Nil(t, hit["building_id"])
	require.Nil(t, hit["unit_id"])
	require.Equal(t, "unlocated", resolution("8802")["status"])
	sql(`UPDATE offers SET location=ST_SetSRID(ST_Point(23.5,42.71),4326) WHERE external_id='8800'`)
	changed := resolution("8800")
	require.Equal(t, "approximate", changed["status"])
	require.NotEqual(t, hit["fingerprint"], changed["fingerprint"])
	// Source spelling must not split a district or merge nearby subdivisions.
	for _, labels := range [][5]string{
		{"Център", "Tsentar", "Center", "Люлин Център", "Център"},
		{"Malinova Dolina", "Малинова долина", "Malinova dolina", "в.з. Малинова долина", "Малинова долина"},
		{"Младост 1", "Mladost 1", "Младост 1", "Младост 1А", "Младост 1"},
		{"New Name", "New Name", "New Name", "Other Name", "New Name"},
	} {
		_, err := db.Exec(ctx, `UPDATE offer_observations SET fields=jsonb_set(fields,'{neighborhood}',
		   to_jsonb(CASE external_id WHEN '8800' THEN $1::text WHEN '8801' THEN $2::text
		              WHEN '8812' THEN $4::text ELSE $3::text END))
		   WHERE source='address_sale' AND external_id BETWEEN '8800' AND '8817'`, labels[0], labels[1], labels[2], labels[3])
		require.NoError(t, err)
		result := bounded(subject+"&district="+url.QueryEscape(labels[3]), "comparables")
		require.EqualValues(t, 10, result["comparison"].(map[string]any)["sample"])
		require.Equal(t, labels[4], result["comparison"].(map[string]any)["district"])
		var choices []string
		for _, area := range bounded("", "facets")["areas"].([]any) {
			choices = append(choices, area.(map[string]any)["neighborhood"].(string))
		}
		require.Contains(t, choices, labels[4])
		for _, alias := range labels[:3] {
			if alias != labels[4] {
				require.NotContains(t, choices, alias)
			}
		}
		for _, name := range labels[:3] {
			district := "&district=" + url.QueryEscape(name)
			report := bounded(district+"&type=3-bedroom+apartment", "neighborhood")["benchmarks"].([]any)
			require.Len(t, report, 2)
			row := report[0].(map[string]any)
			require.EqualValues(t, 11, row["n"])
			require.EqualValues(t, 1000, row["median"])
			require.EqualValues(t, 12, row["city_n"])
			require.Nil(t, report[1].(map[string]any)["median"])
			require.Len(t, bounded(district+"&type=3-bedroom+apartment", "inventory")["offers"], 14)
		}
		for _, raw := range result["offers"].([]any) {
			require.NotEqual(t, labels[3], raw.(map[string]any)["neighborhood"])
		}
	}
	// No observation is published when the collector fails. Only an
	// allowlisted status crosses the run boundary.
	rejected, fail := imot.process(ctx, db, "collect", true, func() (*scan, error) {
		return nil, fmt.Errorf("%w: untrusted input", errScanValidation)
	})
	require.ErrorIs(t, fail, errScanValidation)
	require.Equal(t, "scan_validation", rejected.Status)
	check(`(SELECT count(*)=1 FROM ingestion_runs WHERE source='imot' AND status='failed'
 AND error_code='scan_validation' AND observed_at IS NULL AND ended_at IS NOT NULL)`)
	migrate("000072_commercial_evidence", "down")
	migrate("000062_scan_reused_observations", "down")
	migrate("000061_listing_locations", "down")
	migrate("000060_gallery_prefix", "down")
	migrate("000059_offer_galleries", "down")
	migrate("000051_cadastre_search", "down")
	migrate("000050_rental_matches", "down")
	migrate("000049_cadastre_floors", "down")
	migrate("000048_cadastre", "down")
	migrate("000058_city_houses", "down")
	migrate("000055_imot", "down")
	migrate("000054_imoti", "down")
	migrate("000053_apartment_sales", "down")
	migrate("000047_bgproperties_ingestion", "down")
	migrate("000046_address_price_history", "down")
	check("(SELECT count(*)=2 FROM adres_locations)")
	migrate("000045_offer_ingestion", "down")
}

func TestCollectionFailureCodes(t *testing.T) {
	for i, code := range []string{"imot_access", "imot_throttled", "imot_fetch", "imot_catalogue_moved",
		"imot_coverage", "imot_price_format", "imot_scope", "imot_format", "collection_or_validation"} {
		err := exec.CommandContext(t.Context(), "sh", "-c", `exit "$1"`, "collector", strconv.Itoa(40+i)).Run()
		require.Error(t, err)
		require.Equal(t, code, imot.failureCode(fmt.Errorf("collector failed: %w", err)))
		require.Equal(t, code, imotSale.failureCode(err))
		require.Equal(t, "collection_or_validation", imoti.failureCode(err))
	}
	require.Equal(t, "collection_or_validation", imot.failureCode(fmt.Errorf("exit status 40")))
}

func TestScheduleContinuesAfterFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	calls := 0
	schedule(ctx, func(now time.Time) time.Time { return now.Add(20 * time.Millisecond) }, func(scan context.Context) error {
		calls++
		if calls == 1 {
			return fmt.Errorf("simulated failure")
		}
		cancel()
		return nil
	})
	require.Equal(t, 2, calls)
}

func TestShadowRejectsWriteTargets(t *testing.T) {
	t.Setenv("SHADOW_DATABASE_URL", "unused")
	for _, flag := range []string{"--apply", "--local-compose", "--disposable-port=1234"} {
		require.ErrorContains(t, run(context.Background(), []string{"collect", "--live", "--shadow", flag}), "shadow comparison")
	}
}

func TestNextSofiaScan(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Sofia")
	require.NoError(t, err)
	for input, want := range map[string]string{
		"2026-12-18T08:59:59": "2026-12-18T09:00:00+02:00",
		"2026-12-18T09:00:00": "2026-12-18T12:00:00+02:00",
		"2026-12-18T12:30:00": "2026-12-18T15:00:00+02:00",
		"2026-12-18T15:00:00": "2026-12-21T09:00:00+02:00",
		"2026-12-21T18:00:00": "2026-12-22T09:00:00+02:00",
		"2026-03-27T23:00:00": "2026-03-30T09:00:00+03:00",
		"2026-10-24T11:00:00": "2026-10-26T09:00:00+02:00",
	} {
		now, err := time.ParseInLocation("2006-01-02T15:04:05", input, loc)
		require.NoError(t, err)
		require.Equal(t, want, nextScan(now).Format(time.RFC3339), input)
	}
}

func TestPublisherRejectsOtherTargets(t *testing.T) {
	t.Setenv("RENTAL_PUBLISH_URL", "unused")
	for _, flag := range []string{"--local-compose", "--dry-run", "--shadow", "--disposable-port=1234"} {
		require.ErrorContains(t, run(t.Context(), []string{"collect", "--publish", "--apply", "--live", flag}), "publication requires")
	}
	require.ErrorContains(t, run(t.Context(), []string{"replay", "--publish", "--apply", "--file", "unused"}), "publication requires")
	require.ErrorContains(t, run(t.Context(), []string{"collect", "--publish", "--live"}), "publication requires")
}

func TestSaleCadence(t *testing.T) {
	weekend := time.Date(2026, 12, 19, 3, 20, 0, 0, time.UTC)
	require.Equal(t, weekend, nextSaleScan(weekend.Add(-time.Second)))
	require.Equal(t, weekend.Add(3*time.Hour), nextSaleScan(weekend))
}

func TestPublicationWindows(t *testing.T) {
	friday := time.Date(2026, 12, 18, 9, 0, 0, 0, time.FixedZone("EET", 7200))
	for _, p := range portals {
		require.True(t, p.publicationAllowed(friday))
		for _, offset := range []time.Duration{-time.Minute, 9 * time.Hour, 24 * time.Hour} {
			require.Equal(t, p.sale(), p.publicationAllowed(friday.Add(offset)), p.key)
		}
	}
}

func TestSalePublisherRequiresLiveTarget(t *testing.T) {
	t.Setenv("RENTAL_PUBLISH_URL", "")
	args := []string{"collect", "--publish", "--live", "--apply", "--source", "address_sale"}
	require.ErrorContains(t, run(t.Context(), args), "publication requires")
	t.Setenv("RENTAL_PUBLISH_URL", "unused")
	require.ErrorContains(t, run(t.Context(), append(args, "--local-compose")), "publication requires")
	require.ErrorContains(t, run(t.Context(), []string{"replay", "--source", "home2u_sale", "--publish", "--apply", "--file", "unused"}), "publication requires")
}

func TestCollectorRejectsCustomExecutable(t *testing.T) {
	require.ErrorContains(t, run(t.Context(), []string{"collect", "--live", "--python", "/bin/sh"}), "use python3")
}
