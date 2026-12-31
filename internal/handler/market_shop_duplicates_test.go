package handler

import (
	"encoding/json"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

func TestShopDuplicateProjection(t *testing.T) {
	require.Contains(t, marketDetail(false), "'possible_duplicates', "+marketShopDuplicates)
	require.NotContains(t, marketDetail(true), "possible_duplicates")
	require.NotContains(t, marketCard, "possible_duplicates")
}

func TestShopDuplicateHints(t *testing.T) {
	db := os.Getenv("RENTAL_TEST_DATABASE_URL")
	if db == "" {
		t.Skip("set RENTAL_TEST_DATABASE_URL for cross-portal shop matching")
	}
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, db)
	require.NoError(t, err)
	defer func() { require.NoError(t, conn.Close(ctx)) }()

	// The same external ID occurs on two portals and in the sales market.
	// Keep an older version of the candidate with the same terms as well.
	_, err = conn.Exec(ctx, `
 CREATE TEMP TABLE offers(source text,external_id text,current_observation int,property_group uuid,
   missing_count int DEFAULT 0, location geometry(Point,4326),lifecycle text DEFAULT 'active',
   first_seen timestamptz DEFAULT '2026-03-20 12:00Z',last_seen timestamptz DEFAULT '2026-03-29 12:00Z',
   PRIMARY KEY(source,external_id));
 CREATE TEMP VIEW located_offers AS SELECT *,NULL::text AS location_rule FROM offers;
 CREATE TEMP TABLE current_commercial_evidence(source text,external_id text,detail jsonb);
 CREATE TEMP TABLE offer_observations(id int PRIMARY KEY,fields jsonb,geo_source text,canonical_url text);
 INSERT INTO offers(source,external_id,current_observation) VALUES ('imot','11',1),('address','11',2),('imot_sale','11',3);
 INSERT INTO offer_observations(id,fields,canonical_url) SELECT id,jsonb_build_object(
   'area_sqm',100,'price_eur',1800,'currency','EUR','period','month','transaction','rent',
   'property_type',CASE WHEN id=1 THEN 'Магазин' ELSE 'Shop' END,
   'neighborhood',CASE WHEN id=1 THEN 'Lozenets' ELSE 'Лозенец' END,
   'vat','unknown','floor',CASE WHEN id=2 THEN 0 END), 'https://address.bg/offer11'
 FROM generate_series(1,4) id;`)
	require.NoError(t, err)

	// A user's search filters and current page cannot hide a potential match.
	args, err := marketParams(url.Values{
		"view": {"detail"}, "offer_source": {"imot"}, "offer": {"11"},
		"source": {"imot"}, "limit": {"1"}, "max": {"50"},
	}, false)
	require.NoError(t, err)
	const query = marketBase + `
 SELECT ` + marketShopDuplicates + ` FROM categorized p WHERE p.source=@offerSource AND p.external_id=@offer`
	check := func(t *testing.T, sql, evidence string, params ...any) {
		t.Helper()
		tx, err := conn.Begin(ctx)
		require.NoError(t, err)
		defer func() { require.NoError(t, tx.Rollback(ctx)) }()
		if sql != "" {
			_, err = tx.Exec(ctx, sql, params...)
			require.NoError(t, err)
		}
		var raw []byte
		require.NoError(t, tx.QueryRow(ctx, query, args).Scan(&raw))
		if evidence == "" {
			require.JSONEq(t, "[]", string(raw))
			return
		}
		var matches []map[string]any
		require.NoError(t, json.Unmarshal(raw, &matches))
		require.Len(t, matches, 1)
		item := matches[0]
		require.Equal(t, "address", item["source"])
		require.EqualValues(t, 11, item["offer_id"])
		require.EqualValues(t, 100, item["area_sqm"])
		require.EqualValues(t, 1800, item["price_eur"])
		require.EqualValues(t, 0, item["floor"])
		require.Equal(t, "unknown", item["vat"])
		require.NotEmpty(t, item["first_seen"])
		require.NotEqual(t, item["first_seen"], item["scraped_at"])
		require.NotEmpty(t, item["scraped_at"])
		require.Equal(t, evidence, item["evidence"])
		require.NotContains(t, item, "lat")
		require.NotContains(t, item, "lng")
		if evidence == "nearby_pins" {
			require.InDelta(t, 56, item["distance_m"], 1)
		} else {
			require.Nil(t, item["distance_m"])
		}
	}

	check(t, "", "same_terms")
	for _, id := range []string{"imot:11", "address:11"} {
		args["pinIssues"] = map[string]string{id: "Outside the advertised neighborhood"}
		check(t, "", "")
	}
	args["pinIssues"] = "{}"
	check(t, `INSERT INTO current_commercial_evidence VALUES('imot','11','{"floor":{"status":"structured","value":0}}')`, "same_terms")
	check(t, `INSERT INTO current_commercial_evidence VALUES('imot','11','{"vat":{"status":"text","value":"included"}}')`, "same_terms")
	check(t, `INSERT INTO current_commercial_evidence VALUES('imot','12','{"vat":{"status":"conflict"}}')`, "same_terms")
	check(t, `INSERT INTO current_commercial_evidence VALUES('imot_sale','11','{"vat":{"status":"conflict"}}')`, "same_terms")
	for _, warning := range []string{
		`{"floor":{"status":"structured","value":1}}`,
		`{"floor":{"status":"conflict"}}`,
		`{"vat":{"status":"conflict"}}`,
		`{"vat":{"status":"structured","value":"not_charged"}}`,
	} {
		insert := "INSERT INTO current_commercial_evidence VALUES ('imot','11',$1::jsonb)"
		check(t, insert, "", warning)
		args["offerSource"] = "address"
		check(t, insert, "", warning)
		args["offerSource"] = "imot"
	}
	check(t, `UPDATE offer_observations SET fields=fields||'{"floor":0}' WHERE id=1`, "same_floor")
	check(t, `UPDATE offers SET location=ST_Point(23.3,42.68+current_observation*0.0005,4326)`, "nearby_pins")
	for name, sql := range map[string]string{
		"conflicting pins":          `UPDATE offers SET location=ST_Point(23.3,42.68+current_observation*0.005,4326)`,
		"conflicting floors":        `UPDATE offer_observations SET fields=fields||'{"floor":1}' WHERE id=1`,
		"another on subject portal": `INSERT INTO offers(source,external_id,current_observation) VALUES ('imot','12',4)`,
		"another on third portal":   `INSERT INTO offers(source,external_id,current_observation) VALUES ('home2u','12',4)`,
		"only same portal":          `UPDATE offers SET source='imot',external_id='12' WHERE current_observation=2`,
		"already grouped":           `UPDATE offers SET property_group='00000000-0000-0000-0000-000000000001'`,
		"grouped candidate":         `UPDATE offers SET property_group='00000000-0000-0000-0000-000000000001' WHERE current_observation=2`,
		"missed shop":               `UPDATE offers SET missing_count=1 WHERE current_observation=1`,
		"missed candidate":          `UPDATE offers SET missing_count=1 WHERE current_observation=2`,
		"withdrawn":                 `UPDATE offers SET lifecycle='withdrawn' WHERE current_observation=2`,
		"broad district":            `UPDATE offer_observations SET fields=fields||'{"neighborhood":"Sofia"}'`,
		"subject wrong currency":    `UPDATE offer_observations SET fields=fields||'{"currency":"USD"}' WHERE id=1`,
	} {
		t.Run(name, func(t *testing.T) { check(t, sql, "") })
	}
	for _, patch := range []string{
		`{"neighborhood":"Mladost 1"}`, `{"property_type":"Office"}`, `{"price_from":true}`,
		`{"vat":"excluded"}`, `{"area_sqm":"99.99"}`, `{"area_max_sqm":101}`, `{"price_eur":1799}`,
		`{"transaction":"sale"}`, `{"period":"year"}`, `{"price_usd":1800}`,
	} {
		t.Run(patch, func(t *testing.T) {
			check(t, `UPDATE offer_observations SET fields=fields||$1::jsonb WHERE id=2`, "", patch)
		})
	}
}
