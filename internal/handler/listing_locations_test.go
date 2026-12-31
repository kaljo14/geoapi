package handler

import (
	"context"
	"encoding/json"
	"os"
	"strings"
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
 CREATE TABLE cadastre_buildings(dataset_id text,building_id text,address text,geom geometry,purpose text);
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
	migrate("000072_commercial_evidence.up")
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
	t.Run("commercial detail remains separate", func(t *testing.T) {
		const payload = `{"category":"building","building":"68134.1.2.3","rule":"imot-property-v3",
		 "commercial":{"rule":"imot-commercial-v1","kind":"Магазин","district":"Лозенец",
		  "area":"75.00","price":"2000.00","unknown":"discard",
		  "floor":{"status":"structured","value":0},"vat":{"status":"text","value":"not_charged"}}}`
		exec(`INSERT INTO offers(source,external_id,current_observation,last_seen)
 VALUES ('imot','6',6,now()),('imot_sale','7',7,now());
 INSERT INTO offer_observations VALUES (6,'url','{"property_type":"Магазин","neighborhood":"Лозенец",
 "area_sqm":"75.00","price_eur":"2000.00","transaction":"rent","period":"month","currency":"EUR",
 "floor":null,"vat":"unknown"}');
 INSERT INTO offer_observations SELECT 7,'sale',fields||'{"transaction":"sale","period":"total"}' FROM offer_observations WHERE id=6;`)
		store("6", 6, payload)
		check(`SELECT count(*)=1 AND bool_and(detail->>'review_only'='true' AND detail->>'source'='imot_detail'
 AND detail->>'observation_id'='6' AND detail->>'checked_at' IS NOT NULL AND detail#>>'{floor,status}'='structured'
 AND detail#>'{floor,value}'='0'::jsonb AND detail#>>'{vat,value}'='not_charged') FROM current_commercial_evidence`)
		check(`SELECT NOT (evidence ? 'commercial') AND NOT (commercial ?| ARRAY['area','price','district','unknown'])
 FROM listing_location_evidence WHERE external_id='6'`)
		check("SELECT count(location)=0 FROM located_offers")
		withFeatures := func(fields string) string {
			return strings.Replace(payload, `"unknown":"discard"`, `"attributes":`+fields, 1)
		}
		for _, invalid := range []string{
			`null`, `true`, `"unknown"`, `{"contact":"hidden"}`, `{"storeys":-1}`, `{"storeys":"7"}`,
			`{"gas":1}`, `{"gas":null}`, `{"year":2999}`, `{"year":1799}`, `{"tec":"unknown"}`,
			`{"construction":"brick","extra":false}`, `{"storeys":2.5}`, `{"year":2020.5}`,
			`{"construction":"brick","commissioning":[2005,1995]}`, `{"commissioning":[2005,2010]}`,
			`{"construction":"brick","commissioning":[2000,1998,2020]}`, `{"commissioning":"[2000, 2005]"}`,
			`{"construction":"brick","commissioning":[1995,2005],"year":2003}`,
			`{"construction":"brick","commissioning":[2005,2099]}`,
		} {
			store("6", 6, withFeatures(invalid))
			check("SELECT NOT (detail ? 'attributes') FROM current_commercial_evidence WHERE external_id='6'")
		}
		check(`SELECT NOT commercial_attributes_valid('{"storeys":2}', '{"status":"structured","value":3}')
 AND NOT commercial_attributes_valid('{"storeys":5}', '{"status":"text","value":3}')`)
		store("6", 6, withFeatures(`{"commissioning":[1995,2005],"construction":"epk"}`))
		check("SELECT detail#>'{attributes,commissioning}'='[1995,2005]'::jsonb FROM current_commercial_evidence")
		const supported = `{"gas":false,"tec":"local","year":1995,"construction":"brick","storeys":5}`
		store("6", 6, withFeatures(supported))
		check("SELECT detail->'attributes'='" + supported + "'::jsonb FROM current_commercial_evidence WHERE external_id='6'")
		exec("CREATE TEMP TABLE saved_hash AS SELECT fingerprint FROM listing_location_candidates WHERE external_id='6'")
		store("6", 6, strings.Replace(withFeatures(supported), "not_charged", "included", 1))
		check("SELECT fingerprint=(SELECT fingerprint FROM saved_hash) FROM listing_location_candidates WHERE external_id='6'")
		check("SELECT fields->>'vat'='unknown' AND fields->>'floor' IS NULL FROM offer_observations WHERE id=6")
		exec(`UPDATE offer_observations SET fields=fields||'{"floor":1,"vat":"excluded"}' WHERE id=6`)
		check(`SELECT NOT (detail->'attributes' ? 'storeys') AND detail#>>'{attributes,tec}'='local'
 AND detail->'floor'='{"status":"conflict"}'::jsonb AND detail->'vat'='{"status":"conflict"}'::jsonb
 FROM current_commercial_evidence`)
		for _, update := range []string{"missing_count=1", "lifecycle='withdrawn'", "current_observation=7",
			"last_seen=now()-interval '8 days'", "location=ST_Point(23.32,42.68,4326)"} {
			exec("UPDATE offers SET " + update + " WHERE external_id='6'")
			check("SELECT count(*)=0 FROM current_commercial_evidence")
			exec("UPDATE offers SET missing_count=0,lifecycle='active',current_observation=6,last_seen=now(),location=NULL WHERE external_id='6'")
		}
		// A pre-migration worker can still write a new location check.
		// It must never extend the life of a commercial detail or carry it
		// to a different catalogue observation.
		exec("UPDATE listing_location_evidence SET checked_at=now()")
		check("SELECT count(*)=0 FROM current_commercial_evidence")
		exec("UPDATE listing_location_evidence SET checked_at=commercial_checked_at,commercial_observation_id=5")
		check("SELECT count(*)=0 FROM current_commercial_evidence")
		exec("UPDATE listing_location_evidence SET commercial_observation_id=6,checked_at=now()-interval '8 days',commercial_checked_at=now()-interval '8 days'")
		check("SELECT count(*)=0 FROM current_commercial_evidence")
		for _, swap := range [][2]string{{"75.00", "75.01"}, {"2000.00", "1900.00"}, {"Магазин", "Офис"},
			{"Лозенец", "Център"}, {"not_charged", "unknown"}, {"structured", "conflict"}, {"text", "absent"},
			{`"value":0`, `"value":"0"`}, {`"value":0`, `"value":0,"excerpt":"unsafe"`}, {"building\"", "unavailable\""}} {
			store("6", 6, strings.Replace(payload, swap[0], swap[1], 1))
			check("SELECT count(*)=0 FROM current_commercial_evidence")
			check(`SELECT evidence='{"category":"unavailable","rule":"imot-property-v3"}'::jsonb
 AND commercial_observation_id IS NULL AND commercial_checked_at IS NULL
 FROM listing_location_evidence WHERE external_id='6'`)
		}
		exec(`UPDATE offer_observations SET canonical_url='https://www.imot.bg/obiava-2m111111111111111-dava-pod-naem-magazin-grad-sofiya-lozenets' WHERE id=6`)
		target := galleryTarget{"imot", "6", "https://www.imot.bg/obiava-2m111111111111111-dava-pod-naem-magazin-grad-sofiya-lozenets", 6}
		if err := storeEvidence(ctx, pool, target, json.RawMessage(`{"rule":"imot-property-v3","category":"building","building":"68134.1.2.3"}`)); err != nil {
			t.Fatal(err)
		}
		check("SELECT count(*)=0 FROM listing_location_candidates WHERE external_id='6'")
		t.Run("a later street conflict revokes display and prevents approval", func(t *testing.T) {
			check(`SELECT commercial_road_check('ул. Тестова','улица „ТЕСТОВА“ №17а')='aligned'
 AND commercial_road_check('ул. Тестова','бул. Тестова №17')='type_conflict'
 AND commercial_road_check('пл. Тестова','пл. Друга №17')='name_conflict'
 AND commercial_road_check('ул. Тестова','ул. Тестова №17-19')='unresolved'
 AND commercial_road_check('ул. Тестова','ул. Тестова №17, ул. Тестова №19')='unresolved'
 AND commercial_road_check(NULL,'ул. Тестова №17')='no_heading'`)
			ad := target
			ad.URL += "-ul-testova"
			exec(`UPDATE offer_observations SET canonical_url=canonical_url||'-ul-testova' WHERE id=6;
 UPDATE cadastre_buildings SET address='бул. Тестова №17а'`)
			write := func(body string) {
				t.Helper()
				if err := storeEvidence(ctx, pool, ad, json.RawMessage(body)); err != nil {
					t.Fatal(err)
				}
			}
			write(payload)
			const approve = `SELECT review_listing_location(fingerprint,'approve','tester','synthetic building')
 FROM listing_location_candidates WHERE external_id='6'`
			exec(approve)
			exec("SELECT release_location_rule('cadastre-id-v1','tester')")
			check("SELECT location IS NOT NULL FROM located_offers WHERE external_id='6'")
			labeled := strings.Replace(payload, `"unknown":"discard"`, `"street_label":"ул. Тестова"`, 1)
			write(labeled)
			check(`SELECT validation='conflicting evidence' AND evidence->>'road_check'='type_conflict'
 FROM listing_location_candidates WHERE external_id='6'`)
			check("SELECT NOT (detail ? 'street_label') FROM current_commercial_evidence WHERE external_id='6'")
			check("SELECT location IS NULL FROM located_offers WHERE external_id='6'")
			if _, err := pool.Exec(ctx, approve); err == nil {
				t.Fatal("approved a contradictory street")
			}
			exec(`UPDATE cadastre_buildings SET address='ул. Тестова №17а'`)
			write(labeled)
			check(`SELECT validation='pending' AND evidence->>'road_check'='aligned'
 AND evidence->>'road_dataset'='dataset' FROM listing_location_candidates WHERE external_id='6'`)
			check("SELECT location IS NULL FROM located_offers WHERE external_id='6'")
			exec(approve)
			check("SELECT location IS NOT NULL FROM located_offers WHERE external_id='6'")
			write(strings.Replace(labeled, "not_charged", "included", 1))
			check("SELECT location IS NOT NULL FROM located_offers WHERE external_id='6'")
			write(strings.Replace(labeled, `"category":"building",`, `"category":"building","address":"бул. Тестова №17а",`, 1))
			check("SELECT location IS NULL FROM located_offers WHERE external_id='6'")
			check("SELECT validation='conflicting evidence' FROM listing_location_candidates WHERE external_id='6'")
			exec(`DELETE FROM listing_location_releases WHERE rule='cadastre-id-v1';
 UPDATE offer_observations SET canonical_url=replace(canonical_url,'-ul-testova','') WHERE id=6`)
		})
		// A repeated house number and a garage are insufficient to
		// establish that a numeric name is a road in this district.
		target.URL += "-ul-328"
		exec(`UPDATE offer_observations SET canonical_url=canonical_url||'-ul-328' WHERE id=6;
 INSERT INTO cadastre_buildings
 SELECT dataset_id,'68134.1.2.'||i,'гр. София, ул. "328" №'||(CASE WHEN i=6 THEN 7 ELSE 5 END),
 geom,CASE WHEN i=6 THEN 'Гараж' ELSE 'Търговска сграда' END
 FROM cadastre_buildings CROSS JOIN generate_series(4,6)i;`)
		withLabel := func(label string) {
			t.Helper()
			streetOnly := strings.Replace(payload, `"category":"building","building":"68134.1.2.3"`, `"category":"street"`, 1)
			labelled := strings.Replace(streetOnly, `"unknown":"discard"`, `"street_label":"`+label+`"`, 1)
			if err := storeEvidence(ctx, pool, target, json.RawMessage(labelled)); err != nil {
				t.Fatal(err)
			}
		}
		withLabel("ул. 328")
		check("SELECT NOT (detail ? 'street_label') FROM current_commercial_evidence")
		exec("UPDATE cadastre_buildings SET purpose='Търговска сграда' WHERE purpose='Гараж'")
		for _, bad := range []string{"ул. 328-7", "ул. 328 №5А", "ул. 328 / 7", "ул. 328 №7-9"} {
			_, err := pool.Exec(ctx, "UPDATE cadastre_buildings SET address=$1 WHERE building_id='68134.1.2.6'", bad)
			if err != nil {
				t.Fatal(err)
			}
			check("SELECT commercial_street_dataset('Лозенец','328') IS NULL")
		}
		exec("UPDATE cadastre_buildings SET address='ул. 328 №7' WHERE building_id='68134.1.2.6'")
		withLabel("ул. 328")
		check(`SELECT detail->>'street_label'='ул. 328' AND detail->>'street_dataset'='dataset' FROM current_commercial_evidence`)
		exec("UPDATE cadastre_current SET dataset_id='other'")
		check("SELECT NOT (detail ? 'street_label') FROM current_commercial_evidence")
		exec(`UPDATE cadastre_current SET dataset_id='dataset';
 INSERT INTO sofiaplan_neighborhoods SELECT '{"kvname":"КВ. ЛОЗЕНЕЦ"}',geom FROM sofiaplan_neighborhoods`)
		withLabel("ул. 328")
		check("SELECT NOT (detail ? 'street_label') FROM current_commercial_evidence")
		exec("DELETE FROM sofiaplan_neighborhoods WHERE properties->>'kvname'='КВ. ЛОЗЕНЕЦ'")
		for _, bad := range []string{"ул. 327", "ул. Грешна", "бул. 328", "ул. Тестова №2"} {
			withLabel(bad)
			check("SELECT NOT (detail ? 'street_label') FROM current_commercial_evidence")
		}
		exec("UPDATE offer_observations SET canonical_url=replace(canonical_url,'ul-328','bul-tsar-boris-iii') WHERE id=6")
		target.URL = strings.Replace(target.URL, "ul-328", "bul-tsar-boris-iii", 1)
		withLabel("бул. Цар Борис III")
		check(`SELECT detail->>'street_label'='бул. Цар Борис III' AND NOT (detail ? 'street_dataset') FROM current_commercial_evidence`)
		exec("DELETE FROM cadastre_buildings WHERE building_id<>'68134.1.2.3'")
		check("SELECT count(location)=0 FROM located_offers")
		store("6", 6, payload) // Earlier URL must no longer update this listing.
		check("SELECT detail ? 'street_label' FROM current_commercial_evidence")
		for _, target := range []galleryTarget{{"imot_sale", "7", "other", 7}, {"imot_sale", "7", "sale", 6},
			{"imot_sale", "7", "sale", 7}} {
			if err := storeEvidence(ctx, pool, target, json.RawMessage(payload)); err != nil {
				t.Fatal(err)
			}
			if target.URL == "sale" && target.Observation == 7 {
				check("SELECT count(*)=1 FROM current_commercial_evidence WHERE external_id='7'")
			} else {
				check("SELECT count(*)=0 FROM current_commercial_evidence WHERE external_id='7'")
			}
		}
		exec("DELETE FROM offers WHERE external_id IN ('6','7')")
	})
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
	migrate("000072_commercial_evidence.down")
	migrate("000061_listing_locations.down")
}
