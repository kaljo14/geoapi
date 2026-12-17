package handler

import (
	"errors"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

var cadastralBuildingID = regexp.MustCompile(`^[0-9]+(\.[0-9]+){3}$`)

const cadastreFootprints = `
WITH bounds AS (SELECT ST_MakeEnvelope($1, $2, $3, $4, 4326) AS geom),
     buildings AS (
         SELECT b.building_id, b.dataset_id, b.geom
         FROM cadastre_current c JOIN cadastre_buildings b ON b.dataset_id = c.dataset_id
         CROSS JOIN bounds
         WHERE ST_Intersects(b.geom, bounds.geom)
         ORDER BY b.building_id LIMIT 751
     ), numbered AS (SELECT *, row_number() OVER (ORDER BY building_id) AS n FROM buildings)
SELECT json_build_object(
    'type', 'FeatureCollection',
    'partial', count(*) > 750,
    'features', coalesce(json_agg(json_build_object(
        'type', 'Feature',
        'geometry', ST_AsGeoJSON(geom, 9)::json,
        'properties', json_build_object('building_id', building_id, 'version', dataset_id)
    ) ORDER BY n) FILTER (WHERE n <= 750), '[]'::json)
) FROM numbered`

const cadastreBuilding = `
SELECT json_strip_nulls(json_build_object(
    'building_id', b.building_id, 'address', b.address, 'version', d.id,
    'geometry', ST_AsGeoJSON(b.geom,9)::json, 'floors', b.floors, 'purpose', b.purpose, 'footprint_area', round(ST_Area(b.geom::geography)::numeric, 1),
    'source', d.source, 'effective_date', d.effective_date,
    'units', coalesce((SELECT json_agg(json_strip_nulls(json_build_object(
        'id', u.unit_id, 'kind', u.kind, 'entrance', u.entrance, 'floor', u.floor,
        'number', u.number, 'area', u.area, 'purpose', u.purpose, 'address', u.address, 'shapes', u.shapes
    )) ORDER BY u.unit_id) FROM cadastre_units u
    WHERE (u.dataset_id, u.building_id) = (b.dataset_id, b.building_id)), '[]'::json)
))
FROM cadastre_current c
JOIN cadastre_datasets d ON d.id = c.dataset_id
JOIN cadastre_buildings b ON b.dataset_id = d.id
WHERE b.building_id = $1 AND d.id = $2`

func RegisterCadastre(r chi.Router, pool *pgxpool.Pool, logger *zap.Logger) {
	r.Get("/api/cadastre/search", cadastralSearch(pool, logger))
	r.Get("/api/cadastre/rental-area", rentalAreaHandler(pool, logger))
	r.Get("/api/cadastre/buildings", func(w http.ResponseWriter, r *http.Request) {
		bounds, ok := parseCadastreBounds(r.URL.Query().Get("bbox"))
		if !ok {
			http.Error(w, "Expected a bounded west,south,east,north viewport", http.StatusBadRequest)
			return
		}
		writeCadastre(w, pool.QueryRow(r.Context(), cadastreFootprints, bounds[0], bounds[1], bounds[2], bounds[3]), logger)
	})
	r.Get("/api/cadastre/buildings/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, version := chi.URLParam(r, "id"), r.URL.Query().Get("version")
		if len(id) > 80 || !cadastralBuildingID.MatchString(id) || version == "" || len(version) > 128 {
			http.Error(w, "Expected a building ID and dataset version", http.StatusBadRequest)
			return
		}
		writeCadastre(w, pool.QueryRow(r.Context(), cadastreBuilding, id, version), logger)
	})
}

func parseCadastreBounds(raw string) ([4]float64, bool) {
	var box [4]float64
	parts := strings.Split(raw, ",")
	if len(parts) != len(box) {
		return box, false
	}
	for i, part := range parts {
		value, err := strconv.ParseFloat(part, 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			return box, false
		}
		box[i] = value
	}
	west, south, east, north := box[0], box[1], box[2], box[3]
	return box, west >= -180 && east <= 180 && south >= -90 && north <= 90 &&
		east > west && north > south && east-west <= 0.1 && north-south <= 0.08
}

func writeCadastre(w http.ResponseWriter, row pgx.Row, logger *zap.Logger) {
	w.Header().Set("Cache-Control", "no-store")
	var body []byte
	if err := row.Scan(&body); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "Building unavailable in this dataset version", http.StatusNotFound)
			return
		}
		logger.Error("read cadastre", zap.Error(err))
		http.Error(w, "Cadastre unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}
