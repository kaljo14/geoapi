// Package metro publishes validated Sofia service days as atomic revisions.
package metro

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/neofyis/geopulse/internal/metrofeed"
)

type Feed struct {
	Data      *metrofeed.Snapshot
	Day       string
	Retrieved time.Time
	SHA256    string
}

// Publish serializes writers, retains the previous publication and never
// replaces newer service with an older scheduled import.
func Publish(ctx context.Context, db transactionStarter, f Feed) error {
	if f.Data == nil {
		return fmt.Errorf("empty metro feed")
	}
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var paused, stale bool
		err := tx.QueryRow(ctx, `SELECT paused FROM metro_publication FOR UPDATE`).Scan(&paused)
		if err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `SELECT EXISTS (
            SELECT FROM metro_snapshots s JOIN metro_publication p ON s.id=p.active
            WHERE service_date > $1::date OR (service_date=$1 AND retrieved_at > $2 AND sha256<>$3))`,
			f.Day, f.Retrieved, f.SHA256).Scan(&stale)
		if err != nil {
			return err
		}
		if paused || stale {
			return fmt.Errorf("metro refresh paused or stale import for %s", f.Day)
		}
		var id int64
		err = tx.QueryRow(ctx, `INSERT INTO metro_snapshots(service_date,retrieved_at,feed_version,sha256)
  VALUES($1,$2,$3,$4) ON CONFLICT(service_date,sha256) DO NOTHING RETURNING id`, f.Day, f.Retrieved, f.Data.Version, f.SHA256).Scan(&id)
		switch err {
		case pgx.ErrNoRows:
			err = tx.QueryRow(ctx, `SELECT id FROM metro_snapshots WHERE service_date=$1 AND sha256=$2`, f.Day, f.SHA256).Scan(&id)
		case nil:
			err = insert(ctx, tx, id, f.Data)
		}
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE metro_publication SET previous=active, active=$1 WHERE active IS DISTINCT FROM $1`, id); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM metro_snapshots s USING metro_publication p
    WHERE s.id IS DISTINCT FROM p.active AND s.id IS DISTINCT FROM p.previous
    AND s.service_date < $1::date - 7`, f.Day)
		return err
	})
}

func insert(ctx context.Context, tx pgx.Tx, id int64, s *metrofeed.Snapshot) error {
	var batch pgx.Batch
	colors := map[string]string{}
	for _, stop := range s.Stops {
		colors[stop.Line] = "#" + stop.Color
		batch.Queue(`INSERT INTO metro_stations(snapshot_id,line,stop_id,stop_name,route_color,route_text_color,geom)
   VALUES($1,$2,$3,$4,$5,$6,ST_SetSRID(ST_Point($7,$8),4326))`,
			id, stop.Line, stop.ID, stop.Name, stop.Color, stop.TextColor, stop.Lon, stop.Lat)
	}
	for _, shape := range s.Shapes {
		parts := shape.Segments(s.Stops)
		if len(parts) == 0 || len(parts[0].Points) == 0 || len(shape.Points) == 0 {
			return fmt.Errorf("missing geometry for %s", shape.ID)
		}
		reversed := parts[0].Points[0] != shape.Points[0]
		for _, part := range parts {
			b, err := json.Marshal(map[string]any{"type": "LineString", "coordinates": part.Points})
			if err != nil {
				return err
			}
			batch.Queue(`INSERT INTO metro_segments(snapshot_id,line,shape_id,shared,reversed,color,geometry)
    VALUES($1,$2,$3,$4,$5,$6,ST_SetSRID(ST_GeomFromGeoJSON($7::text),4326))`,
				id, shape.Line, shape.ID, part.Shared, reversed, colors[shape.Line], string(b))
		}
	}
	if err := tx.SendBatch(ctx, &batch).Close(); err != nil {
		return err
	}
	// Require both directions of every line to reach every reviewed stop.
	var valid bool
	err := tx.QueryRow(ctx, `SELECT
  (SELECT count(*)=63 AND count(DISTINCT stop_id)=50 FROM metro_stations WHERE snapshot_id=$1)
  AND (SELECT count(DISTINCT (line,shape_id))=8 AND count(*)=12 FROM metro_segments WHERE snapshot_id=$1)
  AND NOT EXISTS (
   SELECT FROM metro_stations s
   WHERE snapshot_id=$1 AND (
    SELECT count(DISTINCT shape_id) FROM metro_segments g
    WHERE g.snapshot_id=s.snapshot_id AND g.line=s.line AND
      ST_DWithin(g.geometry::geography,s.geom::geography,105)
   )<>2)`, id).Scan(&valid)
	if err != nil {
		return err
	}
	if !valid {
		return fmt.Errorf("incomplete metro snapshot or disconnected stations")
	}
	return nil
}

// Rollback also pauses the scheduler, so a failed revision stays withdrawn.
func Rollback(ctx context.Context, db *pgxpool.Pool) error {
	tag, err := db.Exec(ctx, `UPDATE metro_publication SET active=previous, previous=active, paused=true WHERE active IS NOT NULL AND NOT paused`)
	if err == nil && tag.RowsAffected() != 1 {
		return fmt.Errorf("no active metro publication or already paused")
	}
	return err
}
