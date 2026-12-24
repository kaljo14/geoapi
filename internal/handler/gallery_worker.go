package handler

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

type galleryTarget struct {
	Source, ID, URL string
	Observation     int64
}

// Select keys first so a batch only reads 100 observation bodies, even on Imot.
const pendingGalleries = `WITH pending AS MATERIALIZED (
 SELECT o.source, o.external_id, o.current_observation
 FROM offers o LEFT JOIN offer_galleries g USING(source,external_id)
 WHERE o.lifecycle='active' AND o.source=ANY($1)
 AND (g.retry_at IS NULL OR g.retry_at<=now() OR o.last_changed>g.checked_at)
 ORDER BY g.checked_at NULLS FIRST, o.first_seen DESC, o.source, o.external_id LIMIT 100
)
SELECT p.source,p.external_id,b.canonical_url,p.current_observation FROM pending p
JOIN offer_observations b ON b.id=p.current_observation`

// A temporary failure must never replace a good gallery with a cover.
const saveGallery = `INSERT INTO offer_galleries AS g(source,external_id,canonical_url,image_urls,image_prefix,retry_at)
 VALUES($1,$2,$3,$4::jsonb,$5,now()+CASE WHEN $4::jsonb IS NULL THEN interval '12 hours' ELSE interval '7 days' END)
 ON CONFLICT(source,external_id) DO UPDATE SET
 canonical_url=excluded.canonical_url,checked_at=now(),retry_at=excluded.retry_at,
 image_prefix=CASE WHEN g.canonical_url=excluded.canonical_url AND excluded.image_urls IS NULL THEN g.image_prefix ELSE excluded.image_prefix END,
 image_urls=CASE WHEN g.canonical_url=excluded.canonical_url THEN coalesce(excluded.image_urls,g.image_urls)
 ELSE excluded.image_urls END`

// Only share complete directories. Mixed hosts and single photos stay absolute.
func galleryPrefix(urls []string) string {
	if len(urls) < 2 || !strings.HasPrefix(urls[0], "https://") {
		return ""
	}
	prefix := urls[0]
	for _, url := range urls[1:] {
		i := 0
		for i < len(prefix) && i < len(url) && prefix[i] == url[i] {
			i++
		}
		prefix = prefix[:i]
	}
	if end := strings.LastIndexByte(prefix, '/'); end >= len("https://") {
		return prefix[:end+1]
	}
	return ""
}

// The card only needs a preview. Archived listings cannot use the active
// photo endpoint, so keep their entire gallery in the response.
const galleryURLs = `CASE WHEN g.image_prefix IS NULL THEN g.image_urls ELSE
 (SELECT jsonb_agg(g.image_prefix || suffix ORDER BY pos)
  FROM jsonb_array_elements_text(g.image_urls) WITH ORDINALITY AS u(suffix,pos)) END`

const galleryPreview = `CASE WHEN g.image_urls IS NOT NULL THEN
 jsonb_build_array(coalesce(g.image_prefix,'') || (g.image_urls->>0)) END`

// Only the array crosses the HTTP/cache boundary. A completed page may
// contain useful location signals even when the photo gallery is empty.
func splitGallery(body []byte) (json.RawMessage, json.RawMessage, error) {
	if len(body) == 0 || body[0] != '{' {
		return body, nil, nil
	}
	var page struct {
		Photos   json.RawMessage
		Location json.RawMessage
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, nil, err
	}
	if len(page.Photos) == 0 || page.Photos[0] != '[' {
		return nil, nil, errors.New("invalid gallery envelope")
	}
	return page.Photos, page.Location, nil
}

func storeEvidence(ctx context.Context, pool *pgxpool.Pool, t galleryTarget, info json.RawMessage) error {
	if len(info) == 0 || (t.Source != "imot" && t.Source != "imot_sale") {
		return nil
	}
	_, err := pool.Exec(ctx, `INSERT INTO listing_location_evidence AS e(source,external_id,observation_id,evidence)
  SELECT source,external_id,current_observation,$4::jsonb FROM offers
  WHERE source=$1 AND external_id=$2 AND current_observation=$3 AND lifecycle='active' AND location IS NULL
  ON CONFLICT(source,external_id) DO UPDATE SET observation_id=excluded.observation_id,
   evidence=excluded.evidence,checked_at=now() WHERE e.observation_id<=excluded.observation_id`,
		t.Source, t.ID, t.Observation, info)
	return err
}

func storeGallery(ctx context.Context, pool *pgxpool.Pool, t galleryTarget, body []byte) error {
	var urls []string
	if err := json.Unmarshal(body, &urls); err != nil {
		return err
	}
	var prefix *string
	if dir := galleryPrefix(urls); dir != "" {
		prefix = &dir
		for i, url := range urls {
			urls[i] = url[len(dir):]
		}
		var err error
		body, err = json.Marshal(urls)
		if err != nil {
			return err
		}
	}
	if len(urls) == 0 {
		body = nil
	}
	_, err := pool.Exec(ctx, saveGallery, t.Source, t.ID, t.URL, body, prefix)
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
	if _, ok := galleries[portal]; !ok {
		return 0, errors.New("unknown gallery portal")
	}
	cmd := exec.CommandContext(ctx, "python3", "-B", "scraper/gallery.py")
	cmd.Args = append(cmd.Args, portal, "--batch", "--locations")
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
		photos, info, err := splitGallery(scan.Bytes())
		if err != nil {
			return i, err
		}
		if err = storeEvidence(ctx, pool, t, info); err != nil {
			return i, err
		}
		if err = storeGallery(ctx, pool, t, photos); err != nil {
			return i, err
		}
		if scan.Text() == "null" {
			return i, errors.New("portal unavailable")
		}
	}
	return len(targets), nil
}
