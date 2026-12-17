package handler

import (
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

var cadastralUnitID = regexp.MustCompile(`^[0-9]+(\.[0-9]+){4}$`)

const searchCadastre = `
WITH hits AS (
 SELECT b.building_id,b.address,ST_PointOnSurface(b.geom) pt
 FROM cadastre_current c JOIN cadastre_buildings b USING(dataset_id)
 WHERE c.dataset_id=$1 AND (
   ($3='' AND to_tsvector('simple',cadastre_words(b.address)) @@ plainto_tsquery('simple',cadastre_words($2)))
   OR (b.building_id=$3 AND ($4='' OR EXISTS (
      SELECT 1 FROM cadastre_units u
      WHERE (u.dataset_id,u.building_id,u.unit_id)=(b.dataset_id,b.building_id,$4)
   )))
 )
 ORDER BY b.building_id LIMIT 21
)
SELECT coalesce(json_agg(json_strip_nulls(json_build_object(
 'building_id',building_id,'unit_id',nullif($4,''),'address',address,
 'lat',ST_Y(pt),'lng',ST_X(pt))) ORDER BY building_id),'[]'::json) FROM hits`

func cadastralSearch(pool *pgxpool.Pool, logger *zap.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		version := r.URL.Query().Get("version")
		if len(version) == 0 || len(version) > 128 || utf8.RuneCountInString(q) < 3 || len(q) > 256 {
			http.Error(w, "Expected address or cadastral identifier and version", 400)
			return
		}
		var building, unit string
		if cadastralBuildingID.MatchString(q) {
			building = q
		}
		if cadastralUnitID.MatchString(q) {
			building = q[:strings.LastIndexByte(q, '.')]
			unit = q
		}
		writeCadastre(w, pool.QueryRow(r.Context(), searchCadastre, version, q, building, unit), logger)
	}
}

// A portal neighbourhood is a search area, never a point or a property link.
// For broad or partial names return the actual SofiaPlan labels for context.
const rentalArea = `
WITH advertised AS (
 SELECT lower(obs.fields->>'neighborhood') name FROM offers o
 JOIN offer_observations obs ON obs.id=o.current_observation
 WHERE o.source=$1 AND o.external_id=$2 AND o.lifecycle='active' AND o.location IS NULL
), areas AS (
 SELECT properties->>'kvname' label,geom,
  regexp_replace(lower(properties->>'kvname'), '^(жк|кв)[.] *','') district
 FROM sofiaplan_neighborhoods WHERE geom IS NOT NULL
), matched AS (
 SELECT label,geom,district=name exact FROM advertised JOIN areas
 ON district=name OR (name='манастирски ливади - изток' AND district='манастирски ливади')
 OR (name='овча купел' AND district IN ('овча купел 1','овча купел 2'))
)
SELECT json_build_object('type','FeatureCollection','features',coalesce(json_agg(json_build_object(
 'type','Feature','properties',json_build_object('label',label,'exact',exact),
 'geometry',ST_AsGeoJSON(ST_SimplifyPreserveTopology(geom,0.00001),6)::json
) ORDER BY label),'[]'::json)) FROM matched`

func rentalAreaHandler(pool *pgxpool.Pool, logger *zap.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		writeCadastre(w, pool.QueryRow(r.Context(), rentalArea, q.Get("source"), q.Get("offer_id")), logger)
	}
}
