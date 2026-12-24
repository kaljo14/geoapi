package handler

import (
	"encoding/json"
	"errors"
	"net/url"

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
 FROM circles c JOIN sofia_census_2021 g ON g.geometry && ST_Expand(c.pin,0.01)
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
   'source','eurostat_census_2021_v3','method','area_weighted','vintage','2021',
   'cells',coalesce(cells,0),'reason',reason,
   'coverage_pct',CASE WHEN covered IS NOT NULL THEN round((100*covered/total)::numeric,2) END,
   'estimate',CASE WHEN reason IS NULL THEN round(residents) END
 ) AS population FROM quality
)`

// Share the exact surface service revision with the map. A stale service
// date never becomes zero nearby platforms. Metro proximity is separate.
const siteTransit = `, active_surface AS MATERIALIZED (
 SELECT d.id,d.service_date,d.feed_start,d.feed_end FROM surface_publication p JOIN surface_snapshots d ON d.id=p.active
 WHERE d.service_date=(statement_timestamp() AT TIME ZONE 'Europe/Sofia')::date
), platforms AS MATERIALIZED (
 SELECT DISTINCT ON (stop_id) stop_id,stop_name,geom
 FROM active_surface d JOIN surface_stops g ON g.snapshot_id=d.id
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
), transits AS (
 SELECT idx,jsonb_build_object(
   'source','surface_stops','method','scheduled_surface_platforms','records',records,
   'feed_start',feed_start,'feed_end',feed_end,'service_date',service_date,'revision',d.id,
   'count',CASE WHEN records>0 THEN coalesce(nearby,0) END,'stops',coalesce(stops,'[]'::jsonb),
   'reason',CASE WHEN records=0 THEN 'no_data' END
 ) AS transit
 FROM sites LEFT JOIN stop_lists USING(idx) CROSS JOIN (SELECT count(*) AS records FROM platforms) v
 LEFT JOIN active_surface d ON true
)`

// Published current coverage only. Proposed phases are excluded.
const siteParking = `, zones AS MATERIALIZED (
 SELECT zone,geom FROM parking_current
), matches AS (
 SELECT idx,count(DISTINCT zone) AS n,min(zone) AS zone,bool_or(zone IS NULL) AS unknown_label
 FROM sites JOIN zones ON ST_Covers(geom,pin) GROUP BY idx
), membership AS (
 SELECT idx,zone,CASE WHEN n>1 THEN 'conflicting_zones'
  WHEN unknown_label OR (n IS NULL AND (SELECT count(DISTINCT zone) FROM zones)<2) THEN 'no_data' END AS reason
 FROM sites LEFT JOIN matches USING(idx)
), parking_at_pin AS (
 SELECT idx,jsonb_build_object(
   'source','parking_current','method','covers_pin','vintage','2026-12-24','reason',reason,
   'records',(SELECT count(zone) FROM zones),
   'zones',CASE WHEN reason IS NOT NULL THEN NULL WHEN zone IS NULL THEN '[]'::jsonb ELSE jsonb_build_array(zone) END
 ) AS parking FROM membership
)`
