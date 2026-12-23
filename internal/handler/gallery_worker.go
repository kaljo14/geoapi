package handler

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

type galleryTarget struct{ Source, ID, URL string }

// Select keys first so a batch only reads 100 observation bodies, even on Imot.
const pendingGalleries = `WITH pending AS MATERIALIZED (
 SELECT o.source, o.external_id, o.current_observation
 FROM offers o LEFT JOIN offer_galleries g USING(source,external_id)
 WHERE o.lifecycle='active' AND o.source=ANY($1)
 AND (g.retry_at IS NULL OR g.retry_at<=now() OR o.last_changed>g.checked_at)
 ORDER BY g.checked_at NULLS FIRST, o.first_seen DESC, o.source, o.external_id LIMIT 100
)
SELECT p.source,p.external_id,b.canonical_url FROM pending p
JOIN offer_observations b ON b.id=p.current_observation`

// A temporary failure must never replace a good gallery with a cover.
const saveGallery = `INSERT INTO offer_galleries AS g(source,external_id,canonical_url,image_urls,retry_at)
 VALUES($1,$2,$3,$4::jsonb,now()+CASE WHEN $4::jsonb IS NULL THEN interval '12 hours' ELSE interval '7 days' END)
 ON CONFLICT(source,external_id) DO UPDATE SET
 canonical_url=excluded.canonical_url,checked_at=now(),retry_at=excluded.retry_at,
 image_urls=CASE WHEN g.canonical_url=excluded.canonical_url THEN coalesce(excluded.image_urls,g.image_urls)
 ELSE excluded.image_urls END`

func storeGallery(ctx context.Context, pool *pgxpool.Pool, t galleryTarget, body []byte) error {
	var urls []string
	if err := json.Unmarshal(body, &urls); err != nil {
		return err
	}
	if len(urls) == 0 {
		body = nil
	}
	_, err := pool.Exec(ctx, saveGallery, t.Source, t.ID, t.URL, body)
	return err
}

// Run alongside the single API replica. No pool connection is held during HTTP.
func CollectGalleries(ctx context.Context, pool *pgxpool.Pool, logger *zap.Logger) {
	for portal, reader := range galleries {
		go func() {
			for ctx.Err() == nil {
				n, err := galleryBatch(ctx, pool, portal, reader)
				delay := 5 * time.Second
				if n == 0 {
					delay = 5 * time.Minute
				}
				if err != nil {
					logger.Warn("gallery collection paused", zap.String("portal", portal), zap.Int("processed", n), zap.Error(err))
					delay = 15 * time.Minute
				} else if n > 0 {
					logger.Info("gallery batch complete", zap.String("portal", portal), zap.Int("processed", n))
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(delay):
				}
			}
		}()
	}
}

func galleryBatch(parent context.Context, pool *pgxpool.Pool, portal string, reader *galleryReader) (int, error) {
	ctx, cancel := context.WithTimeout(parent, 12*time.Minute)
	defer cancel()
	rows, err := pool.Query(ctx, pendingGalleries, []string{portal, portal + "_sale", portal + "_oblast_sale"})
	if err != nil {
		return 0, err
	}
	targets, err := pgx.CollectRows(rows, pgx.RowToStructByPos[galleryTarget])
	if err != nil || len(targets) == 0 {
		return 0, err
	}
	cmd := exec.CommandContext(ctx, "python3", "-B", "scraper/gallery.py", portal, "--batch")
	in, err := cmd.StdinPipe()
	if err != nil {
		return 0, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return 0, err
	}
	if err = cmd.Start(); err != nil {
		return 0, err
	}
	defer func() { _ = in.Close(); cancel(); _ = cmd.Wait() }()
	enc := json.NewEncoder(in)
	scan := bufio.NewScanner(out)
	scan.Buffer(nil, 1<<20)
	for i, t := range targets {
		select {
		case reader.slot <- struct{}{}:
		case <-ctx.Done():
			return i, ctx.Err()
		}
		err = enc.Encode(t.URL)
		ok := err == nil && scan.Scan()
		<-reader.slot
		if !ok {
			return i, errors.New("gallery reader stopped")
		}
		if err = storeGallery(ctx, pool, t, scan.Bytes()); err != nil {
			return i, err
		}
		if scan.Text() == "null" {
			return i, errors.New("portal unavailable")
		}
	}
	return len(targets), nil
}
