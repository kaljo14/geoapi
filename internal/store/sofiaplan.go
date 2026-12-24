package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// ListNeighborhoodNames returns all neighbourhood names (kvname) sorted alphabetically.
func (q *Queries) ListNeighborhoodNames(ctx context.Context) ([]string, error) {
	rows, err := q.db.Query(ctx, `
		SELECT DISTINCT (properties->>'kvname') AS name
		FROM sofiaplan_neighborhoods
		WHERE properties->>'kvname' <> '---'
		ORDER BY name
	`)
	if err != nil {
		return nil, fmt.Errorf("list neighborhood names: %w", err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

const neighborhoodContextSQL = `
SELECT properties
FROM sofiaplan_neighborhoods
WHERE properties->>'kvname' <> '---'
  AND EXISTS(SELECT 1 FROM map_boundary_publications WHERE revision<>'before-68')
  AND ST_Contains(geom, ST_SetSRID(ST_MakePoint($1, $2), 4326))
ORDER BY ST_Area(geom),id LIMIT 1
`

// scanProperties runs a spatial query and returns the JSONB properties, or nil if no row matches.
func (q *Queries) scanProperties(ctx context.Context, sql string, lng, lat float64) (json.RawMessage, error) {
	var raw []byte
	err := q.db.QueryRow(ctx, sql, lng, lat).Scan(&raw)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return json.RawMessage(raw), nil
}

func (q *Queries) GetNeighborhoodContext(ctx context.Context, lng, lat float64) (json.RawMessage, error) {
	return q.scanProperties(ctx, neighborhoodContextSQL, lng, lat)
}

// Download and verify the edition outside the transaction. Stage all rows and
// check the rendered view before exposing the new data to concurrent readers.
func (q *Queries) PublishNeighborhoods(ctx context.Context, body []byte, revision string) error {
	db, ok := q.db.(interface {
		Begin(context.Context) (pgx.Tx, error)
	})
	if !ok {
		return errors.New("publication needs a transaction")
	}
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout='3s';
   SELECT pg_advisory_xact_lock(297,2019);
   CREATE TEMP TABLE staged_areas(properties jsonb,geom geometry(Geometry,4326)) ON COMMIT DROP`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO staged_areas
   SELECT f->'properties',ST_MakeValid(ST_GeomFromGeoJSON(f->'geometry'))
   FROM jsonb_array_elements($1::jsonb->'features') f
   WHERE $1::jsonb->>'type'='FeatureCollection'`, string(body)); err != nil {
			return err
		}
		var valid bool
		if err := tx.QueryRow(ctx, `SELECT count(*)=310 AND count(distinct properties->>'id')=310
    AND count(*) FILTER(WHERE properties->>'kvname'='---')=5
    AND count(nullif(btrim(properties->>'kvname'),''))=310
    AND count(geom)=310 AND bool_and(ST_Dimension(geom)=2 AND ST_IsValid(geom)
      AND NOT ST_IsEmpty(geom) AND ST_CoveredBy(geom,ST_MakeEnvelope(22.8,42.2,24,43.2,4326)))
    FROM staged_areas`).Scan(&valid); err != nil {
			return err
		}
		if !valid {
			return errors.New("invalid or incomplete Sofia boundaries")
		}
		if _, err := tx.Exec(ctx, `DELETE FROM sofiaplan_neighborhoods;
    INSERT INTO sofiaplan_neighborhoods(properties,geom) SELECT properties,geom FROM staged_areas
      WHERE properties->>'kvname' <> '---';
    REFRESH MATERIALIZED VIEW sofiaplan_neighborhoods_tiles; DROP TABLE pg_temp.staged_areas`); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT count(label)=305 AND count(distinct label)>290 AND max(score)>0
    AND count(geom)>0 AND octet_length(ST_AsMVT(t,'sofiaplan_neighborhoods_tiles'))>0 FROM (
      SELECT label,score,ST_AsMVTGeom(ST_Transform(geom,3857),ST_TileEnvelope(14,9253,6039)) geom
      FROM sofiaplan_neighborhoods_tiles) t`).Scan(&valid); err != nil {
			return err
		}
		if !valid {
			return errors.New("empty or incomplete tile preview")
		}
		_, err := tx.Exec(ctx, `INSERT INTO map_boundary_publications(revision,features,checked_at)
   VALUES($1,$2::jsonb,now()) ON CONFLICT(revision) DO UPDATE SET checked_at=now()`, revision, string(body))
		return err
	})
}
