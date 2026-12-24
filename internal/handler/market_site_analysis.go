package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Pins are an ordered list of [longitude, latitude] pairs. Separate units can
// share an entrance. Preserve their input order, including repeated points.
func siteAnalysisParams(q url.Values, sale bool) (pgx.NamedArgs, error) {
	raw := q.Get("pins")
	invalid := errors.New("invalid Sofia sites")
	var points [][]float64
	if sale || len(q) != 2 || len(q["pins"]) != 1 || len(raw) > 512 ||
		json.Unmarshal([]byte(raw), &points) != nil || len(points) < 1 || len(points) > 5 {
		return nil, invalid
	}
	for _, p := range points {
		if len(p) != 2 || !sofiaSite(p[0], p[1]) {
			return nil, invalid
		}
	}
	return pgx.NamedArgs{"pins": raw}, nil
}

// The city population grid and feed metadata are imported datasets, not
// installed by migrations. Keep the remaining metrics available without them.
// Only fixed SQL fragments are substituted. The request remains parameterized.
func withSiteLayers(ctx context.Context, tx pgx.Tx, query string) (string, error) {
	var grid, feed bool
	err := tx.QueryRow(ctx, `SELECT
 coalesce(has_table_privilege(to_regclass('population_grid'),'SELECT'),false),
 coalesce(has_table_privilege(to_regclass('gtfs_feed_info'),'SELECT'),false)`).Scan(&grid, &feed)
	if err != nil {
		return "", err
	}
	if !grid {
		query = strings.Replace(query, "JOIN population_grid g",
			"JOIN (SELECT NULL::geometry AS geometry, NULL::int AS population WHERE false) g", 1)
	}
	if !feed {
		query = strings.Replace(query, "FROM gtfs_feed_info",
			"FROM (SELECT NULL::text AS feed_start_date, NULL::text AS feed_end_date WHERE false) f", 1)
	}
	return query, nil
}

const marketSiteAnalysis = `WITH sites AS MATERIALIZED (
 SELECT idx,ST_SetSRID(ST_MakePoint((p->>0)::float8,(p->>1)::float8),4326) AS pin
 FROM jsonb_array_elements(@pins::jsonb) WITH ORDINALITY AS points(p,idx)
)` + siteBusinesses + sitePopulation + siteTransit + siteParking + `
SELECT jsonb_build_object('radius',500,'analysed_at',statement_timestamp(),
 'sites',jsonb_agg(jsonb_build_object('index',idx,'categories',categories,
    'population',population,'transit',transit,'parking',parking) ORDER BY idx))
FROM businesses JOIN populations USING(idx) JOIN transits USING(idx) JOIN parking_at_pin USING(idx)`

// Clip in the grid's native European equal-area projection. Count only the
// fraction of each cell inside the circle. Missing residents are not zeros.
// Compare union area to summed area to detect overlapping or repeated cells.
const sitePopulation = `, circles AS MATERIALIZED (
 SELECT idx,pin,ST_Transform(ST_Buffer(pin::geography,500,64)::geometry,3035) AS disk
 FROM sites
), cells AS MATERIALIZED (
 SELECT c.idx,g.population,ST_Transform(g.geometry,3035) AS cell
 FROM circles c JOIN population_grid g ON g.geometry && ST_Expand(c.pin,0.01)
 WHERE g.population>=0 AND ST_IsValid(g.geometry) AND ST_Dimension(g.geometry)=2
), portions AS MATERIALIZED (
 SELECT idx,population,ST_Area(cell) AS area,ST_Intersection(cell,disk) AS part
 FROM cells JOIN circles USING(idx)
), sums AS (
 SELECT idx,count(*) AS cells,sum(population*ST_Area(part)/area) AS residents,
        sum(ST_Area(part)) AS attributed,ST_Area(ST_Union(part)) AS covered
 FROM portions WHERE area>0 AND ST_Area(part)>0 GROUP BY idx
), quality AS (
 SELECT idx,cells,residents,covered,ST_Area(disk) AS total,
   CASE WHEN cells IS NULL THEN 'no_data'
        WHEN attributed-covered>1 THEN 'overlapping_cells'
        WHEN ST_Area(disk)-covered>1 THEN 'partial_coverage' END AS reason
 FROM circles LEFT JOIN sums USING(idx)
), populations AS (
 SELECT idx,jsonb_build_object(
   'source','population_grid','method','area_weighted','vintage',NULL,
   'cells',coalesce(cells,0),'reason',reason,
   'coverage_pct',CASE WHEN covered IS NOT NULL THEN round((100*covered/total)::numeric,2) END,
   'estimate',CASE WHEN reason IS NULL THEN round(residents) END
 ) AS population FROM quality
)`

// The static feed contains platforms, entrance points and other features.
// A GTFS platform record is neither a route nor evidence of today's service.
// Older installations lack location_type, whose GTFS default is stop/platform.
const siteTransit = `, platforms AS MATERIALIZED (
 SELECT DISTINCT ON (stop_id) stop_id,stop_name,geom
 FROM gtfs_stops g
 WHERE coalesce(to_jsonb(g)->>'location_type','') IN ('','0') AND nullif(trim(stop_id),'') IS NOT NULL
   AND nullif(trim(stop_name),'') IS NOT NULL AND geom && ST_MakeEnvelope(23.14,42.54,23.61,42.86,4326)
 ORDER BY stop_id,stop_name,ST_X(geom),ST_Y(geom)
), distances AS MATERIALIZED (
 SELECT idx,stop_id,stop_name,geom,ST_DistanceSphere(pin,geom) AS metres
 FROM sites s JOIN platforms g ON geom && ST_Expand(pin,0.01)
), stops AS (
 SELECT *,row_number() OVER (PARTITION BY idx ORDER BY metres,stop_id) AS rank
 FROM distances WHERE metres<=500
), stop_lists AS (
 SELECT idx,count(*) AS nearby,jsonb_agg(jsonb_build_object(
    'id',stop_id,'name',stop_name,'metres',round(metres::numeric),'lat',ST_Y(geom),'lng',ST_X(geom))
    ORDER BY rank) FILTER(WHERE rank<=10) AS stops
 FROM stops GROUP BY idx
), feed AS (
 SELECT CASE WHEN count(*)=1 THEN min(feed_start_date) END AS first_day,
        CASE WHEN count(*)=1 THEN min(feed_end_date) END AS last_day
 FROM gtfs_feed_info
), valid_feed AS (
 SELECT first_day,last_day FROM feed
 WHERE first_day ~ '^[0-9]{8}$' AND pg_input_is_valid(first_day,'date')
   AND last_day ~ '^[0-9]{8}$' AND pg_input_is_valid(last_day,'date') AND first_day<=last_day
), transits AS (
 SELECT idx,jsonb_build_object(
   'source','gtfs_stops','method','stop_platform_records','records',records,
   'feed_start',first_day::date,'feed_end',last_day::date,'service_date',NULL,
   'count',CASE WHEN records>0 THEN coalesce(nearby,0) END,'stops',coalesce(stops,'[]'::jsonb),
   'reason',CASE WHEN records=0 THEN 'no_data' END
 ) AS transit
 FROM sites LEFT JOIN stop_lists USING(idx) CROSS JOIN (SELECT count(*) AS records FROM platforms) v
 LEFT JOIN valid_feed ON true
)`

// Both legacy imports contain a mix of blue and green polygons. Interpret
// each feature's label, never its table name. These are mapped parking zones,
// not live availability, fees or permission to park at the entrance.
const siteParking = `, polygons AS (
 SELECT properties,geom FROM sofiaplan_parking_green
 UNION ALL SELECT properties,geom FROM sofiaplan_parking_blue
), zones AS MATERIALIZED (
 SELECT CASE trim(both '"' FROM trim(coalesce(properties->>'main_zone',properties->>'razshireni')))
    WHEN 'СИНЯ ЗОНА' THEN 'blue' WHEN 'Синя зона' THEN 'blue'
    WHEN 'ЗЕЛЕНА ЗОНА' THEN 'green' WHEN 'Зелена зона' THEN 'green' END AS zone,geom
 FROM polygons WHERE ST_Dimension(geom)=2 AND ST_IsValid(geom) AND NOT ST_IsEmpty(geom)
), matches AS (
 SELECT idx,count(DISTINCT zone) AS n,min(zone) AS zone,bool_or(zone IS NULL) AS unknown_label
 FROM sites JOIN zones ON ST_Covers(geom,pin) GROUP BY idx
), membership AS (
 SELECT idx,zone,CASE WHEN n>1 THEN 'conflicting_zones'
  WHEN unknown_label OR (n IS NULL AND (SELECT count(DISTINCT zone) FROM zones)<2) THEN 'no_data' END AS reason
 FROM sites LEFT JOIN matches USING(idx)
), parking_at_pin AS (
 SELECT idx,jsonb_build_object(
   'source','sofiaplan_parking','method','covers_pin','vintage',NULL,'reason',reason,
   'records',(SELECT count(zone) FROM zones),
   'zones',CASE WHEN reason IS NOT NULL THEN NULL WHEN zone IS NULL THEN '[]'::jsonb ELSE jsonb_build_array(zone) END
 ) AS parking FROM membership
)`
