package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/neofyis/geopulse/internal/generated"
)

// This is the only SofiaPlan dataset still published as current map context.
// Its catalogue year is independent of when the download was checked.
const neighborhoodSource = "https://api.sofiaplan.bg/datasets/297"
const reviewedBoundary = "6bdddfb00584c48328418cf0fe2c342a6cc573850de465c314ce0ac299bf50cf"

// StartBoundaryReview checks for an approved publication at startup. A new
// source digest needs editorial review. Retry daily while publication is due.
func (a *App) StartBoundaryReview(pool *pgxpool.Pool) {
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for {
			ctx, cancel := context.WithTimeout(a.ctx, 90*time.Second)
			var current bool
			err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM map_boundary_publications
       WHERE revision=$1 AND checked_at > now()-interval '90 days')
       AND (SELECT count(*) FROM sofiaplan_neighborhoods_tiles WHERE label <> '---')=305`, reviewedBoundary).Scan(&current)
			if err == nil && !current {
				err = a.refreshBoundaries(ctx)
			}
			cancel()
			if err != nil && a.ctx.Err() == nil {
				a.logger.Error("SofiaPlan boundary review overdue, previous revision retained", zap.Error(err))
			}
			select {
			case <-a.ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (a *App) ListNeighborhoods(ctx context.Context) ([]string, error) {
	return a.store.ListNeighborhoodNames(ctx)
}

func (a *App) ImportSofiaplan(_ context.Context, layer string) error {
	if layer != "" && layer != "sofiaplan_neighborhoods" {
		return fmt.Errorf("dataset withdrawn from the current map")
	}
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		ctx, cancel := context.WithTimeout(a.ctx, 90*time.Second)
		defer cancel()
		if err := a.refreshBoundaries(ctx); err != nil {
			a.logger.Error("neighborhood publication refused, previous revision retained", zap.Error(err))
		}
	}()
	return nil
}

func (a *App) refreshBoundaries(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, neighborhoodSource, nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("boundary download HTTP %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return err
	}
	if fmt.Sprintf("%x", sha256.Sum256(body)) != reviewedBoundary {
		return fmt.Errorf("source changed, review edition, geometry and district aliases before publishing")
	}
	return a.store.PublishNeighborhoods(ctx, body, reviewedBoundary)
}

// Keep the wire shape for older clients. Unverified prices, historical scores
// and address-level census figures must not leak into current decisions.
func (a *App) GetSofiaplanContext(ctx context.Context, lat, lng float64) (*generated.LocationContext, error) {
	raw, err := a.store.GetNeighborhoodContext(ctx, lng, lat)
	if err != nil {
		return nil, err
	}
	lc := &generated.LocationContext{Lat: lat, Lng: lng}
	if raw != nil {
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, err
		}
		if m == nil {
			return lc, nil
		}
		m["source"] = neighborhoodSource
		m["reference_year"] = 2019
		lc.NeighborhoodProperties = &m
	}
	return lc, nil
}
