package handler

import (
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

func TestTypeOnlySavedSearches(t *testing.T) {
	params := func(raw string) pgx.NamedArgs {
		t.Helper()
		args, err := marketParams(url.Values{"view": {"inventory"}, "searches": {raw}}, false)
		require.NoError(t, err)
		return args
	}
	require.Equal(t, []string{"Office", "Houses"}, params(`[{"type":"Office"},{"type":"къща"}]`)["searchTypes"])
	for _, extra := range []string{
		`"source":"imot"`, `"location":"mapped"`, `"district":"Център"`, `"query":"shop"`, `"vat":"included"`,
		`"max":0`, `"min":0`, `"rate":0`, `"min_price":0`, `"max_area":0`, `"min_rate":0`, `"polygon":[[23,42],[23,43],[24,43]]`,
	} {
		require.Nil(t, params(`[{"type":"Office"},{"type":"Shop",` + extra + `}]`)["searchTypes"], extra)
	}
	for _, raw := range []string{`[]`, `[{}]`, `[{"type":"Shop"},{}]`} {
		args := params(raw)
		require.Nil(t, args["searchTypes"])
		require.Equal(t, true, args["watched"])
	}
}

func TestScopedMarketTypes(t *testing.T) {
	for _, raw := range []string{"", "[]", "null", `[""]`, `[null]`, `["Shop",12]`, `["` + strings.Repeat("a", 257) + `"]`} {
		_, err := marketParams(url.Values{"view": {"watchlist"}, "allowed_types": {raw}}, false)
		require.Error(t, err)
	}
	args, err := marketParams(url.Values{"view": {"inventory"}, "allowed_types": {`["Shop","Office"]`}}, false)
	require.NoError(t, err)
	require.Equal(t, []string{"Shop", "Office"}, args["allowedTypes"])
	require.Equal(t, false, args["watched"])
}

func TestMarketCommercialSearches(t *testing.T) {
	db := os.Getenv("RENTAL_TEST_DATABASE_URL")
	if db == "" {
		t.Skip("set RENTAL_TEST_DATABASE_URL for commercial saved searches")
	}
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, db)
	require.NoError(t, err)
	defer func() { require.NoError(t, conn.Close(ctx)) }()
	_, err = conn.Exec(ctx, `
 CREATE TEMP TABLE offer_observations(id bigint PRIMARY KEY, geo_source text, canonical_url text, fields jsonb);
 CREATE TEMP TABLE located_offers(source text, external_id text, current_observation bigint,
   property_group uuid, lifecycle text, location geometry, location_rule text,
   first_seen timestamptz, last_seen timestamptz, missing_count int);
 INSERT INTO offer_observations(id, fields)
 SELECT id, jsonb_build_object('property_type',kind,'neighborhood',district,'area_sqm',area,'price_eur',1000)
 FROM (VALUES (1,'Магазин','Лозенец',60),(2,'Offices','Лозенец',80),(3,'Соларен парк','Лозенец',90),
              (4,'Двустаен апартамент','Лозенец',50),(5,'Shop','Център',60),(6,'Офис','Лозенец',120))
   AS listings(id,kind,district,area);
 INSERT INTO located_offers(source, external_id, current_observation, lifecycle)
 SELECT source,id::text,id,'active' FROM offer_observations CROSS JOIN unnest(ARRAY['address','address_sale']) source;`)
	require.NoError(t, err)

	// A nonbinding minimum on one rule forces the full saved-search predicate.
	const commercial = `[{"type":"Shop"},{"type":"Office"},{"type":"Заведение"},{"type":"Склад"},
	 {"type":"Търговско помещение"},{"type":"Commercial building"},{"type":"Търговски комплекс"},
	 {"type":"Bar & Restaurant"},{"type":"Workshop / warehouse"},{"type":"Пром. помещение"},
	 {"type":"Фабрика/завод"},{"type":"Автомивка"},{"type":"Автосервиз"},{"type":"Бензиностанция/газстанция"},
	 {"type":"Аптека"},{"type":"Клиника"},{"type":"Лекарски кабинет"},{"type":"Стоматологичен кабинет"},
	 {"type":"Банков офис"},{"type":"Детски център"},{"type":"Дом за възрастни хора"},{"type":"Фитнес зала"},
	 {"type":"Фризьорски/козметичен салон"},{"type":"Спа/соларно студио"},{"type":"Фотографско студио"},
	 {"type":"Хотел"},{"type":"Ферма"},{"type":"Соларен парк"}]`
	equivalent := strings.Replace(commercial, `"Shop"`, `"Shop","min":1`, 1)
	for _, market := range []string{"rental", "sale"} {
		t.Run(market, func(t *testing.T) {
			var scope string
			matches := func(searches, stars string) []string {
				t.Helper()
				q := url.Values{"view": {"inventory"}, "district": {"Лозенец"}, "max_area": {"100"}, "searches": {searches}}
				if scope != "" {
					q.Set("allowed_types", scope)
				}
				if stars != "" {
					q.Set("stars", stars)
				}
				args, err := marketParams(q, market == "sale")
				require.NoError(t, err)
				var ids []string
				err = conn.QueryRow(ctx, marketBase+` SELECT ARRAY(SELECT external_id FROM filtered ORDER BY external_id)`, args).Scan(&ids)
				require.NoError(t, err)
				return ids
			}
			all := matches(commercial, "")
			require.Equal(t, []string{"1", "2", "3"}, all)
			require.Equal(t, all, matches(equivalent, ""))
			require.Equal(t, []string{"1"}, matches(`[{"type":"Shop"},{"type":"Office","max_area":70}]`, ""))
			require.Equal(t, []string{"1", "2", "3", "4"}, matches(commercial, `["address:4","address:5","address:6"]`))
			require.Equal(t, []string{"4"}, matches("[]", `["address:4"]`))
			require.Empty(t, matches("[]", ""))
			scope = `["Shop","Office"]`
			require.Equal(t, []string{"1", "2"}, matches(`[{}]`, `["address:4"]`))
			require.Equal(t, []string{"2"}, matches(`[{"type":"Office"}]`, `["address:4"]`))
			require.Empty(t, matches("[]", `["address:4"]`))
		})
	}
}
