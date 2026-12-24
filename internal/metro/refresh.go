package metro

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/neofyis/geopulse/internal/metrofeed"
)

const source = "https://gtfs.sofiatraffic.bg/api/v1/static"
const maxBytes = 64 << 20

// Stage a private copy so parsing and hashing always see the same bytes.
func Stage(ctx context.Context, path string, date time.Time) (Feed, error) {
	var f Feed
	var reader io.ReadCloser
	if path == "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
		if err != nil {
			return f, err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return f, err
		}
		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			return f, fmt.Errorf("GTFS download: %s", resp.Status)
		}
		reader = resp.Body
	} else {
		// Only the local CLI supplies a path. Keep the final component
		// inside the directory selected by the operator.
		file, err := os.OpenInRoot(filepath.Dir(path), filepath.Base(path))
		if err != nil {
			return f, err
		}
		reader = file
	}
	defer func() { _ = reader.Close() }()
	tmp, err := os.CreateTemp("", "metro-*.zip")
	if err != nil {
		return f, err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, digest), io.LimitReader(reader, maxBytes+1))
	closeErr := tmp.Close()
	if err != nil {
		return f, err
	}
	if closeErr != nil {
		return f, closeErr
	}
	if n > maxBytes {
		return f, fmt.Errorf("GTFS archive exceeds %d bytes", maxBytes)
	}
	f.Retrieved = time.Now().UTC()
	f.SHA256 = fmt.Sprintf("%x", digest.Sum(nil))
	loc, err := time.LoadLocation("Europe/Sofia")
	if err != nil {
		return f, err
	}
	f.Day = date.In(loc).Format(time.DateOnly)
	f.Data, err = metrofeed.Parse(tmp.Name(), date)
	return f, err
}

func refresh(ctx context.Context, db *pgxpool.Pool, log *zap.Logger) error {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	var due bool
	err := db.QueryRow(ctx, `SELECT NOT paused AND (s.service_date IS NULL OR
 s.service_date < (now() AT TIME ZONE 'Europe/Sofia')::date)
 FROM metro_publication p LEFT JOIN metro_snapshots s ON s.id=p.active`).Scan(&due)
	if err != nil || !due {
		return err
	}
	feed, err := Stage(ctx, "", time.Now())
	if err != nil {
		return err
	}
	if err = Publish(ctx, db, feed); err != nil {
		return err
	}
	log.Info("published metro service", zap.String("day", feed.Day), zap.String("sha256", feed.SHA256))
	return nil
}

// Run checks hourly, downloading once per Sofia calendar day. A failed
// download or topology change leaves the last verified revision in place.
func Run(ctx context.Context, db *pgxpool.Pool, log *zap.Logger) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		if err := refresh(ctx, db, log); err != nil {
			log.Warn("metro refresh failed", zap.Error(err))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
