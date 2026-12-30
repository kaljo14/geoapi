package metro

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/neofyis/geopulse/internal/metrofeed"
)

type SurfaceFeed struct {
	*metrofeed.SurfaceDay
	Retrieved time.Time `json:"retrieved_at"`
	SHA256    string    `json:"sha256"`
}

func StageSurface(ctx context.Context, path string, date time.Time) (SurfaceFeed, error) {
	var s SurfaceFeed
	err := withArchive(ctx, path, func(file, hash string, at time.Time) error {
		var err error
		s, err = surfaceFeed(file, hash, at, date)
		return err
	})
	return s, err
}

func surfaceFeed(file, hash string, at, date time.Time) (SurfaceFeed, error) {
	day, err := metrofeed.ParseSurface(file, date)
	if err != nil {
		return SurfaceFeed{}, err
	}
	s := SurfaceFeed{SurfaceDay: day, Retrieved: at, SHA256: hash}
	return s, s.validate()
}

// Guard the Sofia import against a partial archive or date selection failure.
// Service on the reviewed holiday has 87 bus, 17 tram and 17 trolleybus lines.
func (s SurfaceFeed) validate() error {
	if s.SurfaceDay == nil || s.Retrieved.IsZero() {
		return fmt.Errorf("no surface service")
	}
	if s.ServiceHours < 24 || s.ServiceHours > 48 || len(s.Pickups) == 0 {
		return fmt.Errorf("no valid hourly surface service")
	}
	modes := map[string]int{}
	routes := map[string]bool{}
	for _, p := range s.Patterns {
		if !routes[p.Route] {
			routes[p.Route] = true
			modes[p.Mode]++
		}
	}
	if modes["bus"] < 60 || modes["tram"] < 8 || modes["trolleybus"] < 8 || len(s.Stops) < 2200 {
		return fmt.Errorf("insufficient coverage for %s: %v, %d platforms", s.ServiceDate, modes, len(s.Stops))
	}
	return nil
}

// The reviewed service day is about 5 MiB as JSON. Reject oversized
// publications before switching the pointer and cap plain HTTP responses
// independently so corrupt compressed data cannot exhaust the API worker.
const maxSurfaceJSON = 16 << 20

func decodeSurface(payload []byte, limit int64) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	defer func() { _ = gz.Close() }()
	raw, err := io.ReadAll(io.LimitReader(gz, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("surface JSON exceeds %d bytes", limit)
	}
	return raw, nil
}

func PublishSurface(ctx context.Context, db transactionStarter, s SurfaceFeed) error {
	if err := s.validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if len(raw) > maxSurfaceJSON {
		return fmt.Errorf("surface JSON exceeds %d bytes", maxSurfaceJSON)
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(raw); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}

	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var paused bool
		if err := tx.QueryRow(ctx, `SELECT paused FROM surface_publication FOR UPDATE`).Scan(&paused); err != nil {
			return err
		}
		if paused {
			return fmt.Errorf("surface publication paused")
		}
		var stale bool
		err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM surface_publication p JOIN surface_snapshots s ON s.id=p.active
      WHERE s.service_date>$1::date OR (s.service_date=$1 AND s.retrieved_at>$2 AND s.sha256<>$3))`, s.ServiceDate, s.Retrieved, s.SHA256).Scan(&stale)
		if err != nil {
			return err
		}
		if stale {
			return fmt.Errorf("older surface import on %s", s.ServiceDate)
		}
		var id int64
		// During upgrade the same dated feed may already be active without
		// hourly data. Backfill once, atomically with its matching pickups.
		err = tx.QueryRow(ctx, `INSERT INTO surface_snapshots(service_date,feed_start,feed_end,retrieved_at,sha256,payload_gzip,service_hours)
      VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(service_date,sha256) DO UPDATE
      SET payload_gzip=excluded.payload_gzip, service_hours=excluded.service_hours, retrieved_at=excluded.retrieved_at
      WHERE surface_snapshots.service_hours IS NULL RETURNING id`,
			s.ServiceDate, s.Start, s.End, s.Retrieved, s.SHA256, buf.Bytes(), s.ServiceHours).Scan(&id)
		switch err {
		case pgx.ErrNoRows:
			err = tx.QueryRow(ctx, `SELECT id FROM surface_snapshots WHERE service_date=$1 AND sha256=$2`, s.ServiceDate, s.SHA256).Scan(&id)
		case nil:
			stops, marshalErr := json.Marshal(s.Stops)
			if marshalErr != nil {
				return marshalErr
			}
			_, err = tx.Exec(ctx, `INSERT INTO surface_stops(snapshot_id,stop_id,stop_name,mode,geom)
         SELECT $1,key,value->>'name',value->>'mode',ST_SetSRID(ST_Point((value->'point'->>0)::float8,(value->'point'->>1)::float8),4326)
         FROM jsonb_each($2::jsonb) ON CONFLICT(snapshot_id,stop_id) DO NOTHING`, id, stops)
			if err != nil {
				return err
			}
			_, err = tx.CopyFrom(ctx, pgx.Identifier{"surface_pickups"},
				[]string{"snapshot_id", "stop_id", "service_hour", "trip_no", "route_id"},
				pgx.CopyFromSlice(len(s.Pickups), func(i int) ([]any, error) {
					p := s.Pickups[i]
					return []any{id, p.Stop, p.Hour, p.Trip, p.Route}, nil
				}))
		}
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE surface_publication SET previous=active,active=$1 WHERE active IS DISTINCT FROM $1`, id); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM surface_snapshots s USING surface_publication p
      WHERE s.id IS DISTINCT FROM p.active AND s.id IS DISTINCT FROM p.previous AND s.service_date<$1::date-7`, s.ServiceDate)
		return err
	})
}

func RollbackSurface(ctx context.Context, db *pgxpool.Pool) error {
	tag, err := db.Exec(ctx, `UPDATE surface_publication SET active=previous,previous=active,paused=true WHERE active IS NOT NULL AND NOT paused`)
	if err == nil && tag.RowsAffected() != 1 {
		return fmt.Errorf("no active surface publication or already paused")
	}
	return err
}

// SurfaceHandler serves one consistent snapshot through the existing protected
// metro API. Clients compare service_date in Sofia time, even on a failed refresh.
func SurfaceHandler(db *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var payload []byte
		var revision string
		err := db.QueryRow(r.Context(), `SELECT s.payload_gzip,s.service_date::text||'-'||s.sha256||
      CASE WHEN s.service_hours IS NOT NULL THEN '-hourly' ELSE '' END
      FROM surface_snapshots s JOIN surface_publication p ON s.id=p.active`).Scan(&payload, &revision)
		if err != nil {
			w.Header().Set("Retry-After", "60")
			http.Error(w, "Surface schedule unavailable", http.StatusServiceUnavailable)
			return
		}
		tag := `W/"` + revision + `"`
		w.Header().Set("ETag", tag)
		w.Header().Set("Cache-Control", "private, no-cache")
		w.Header().Set("Vary", "Accept-Encoding")
		if r.Header.Get("If-None-Match") == tag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		for _, coding := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
			if strings.TrimSpace(coding) == "gzip" {
				w.Header().Set("Content-Encoding", "gzip")
				_, _ = w.Write(payload)
				return
			}
		}
		raw, err := decodeSurface(payload, maxSurfaceJSON)
		if err != nil {
			http.Error(w, "Surface schedule unreadable", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write(raw)
	}
}
