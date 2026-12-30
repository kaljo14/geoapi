package metro

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/neofyis/geopulse/internal/metrofeed"
)

const source = "https://gtfs.sofiatraffic.bg/api/v1/static"
const maxBytes = 64 << 20

// Stage a private copy so parsing and hashing always see the same bytes.
func withArchive(ctx context.Context, path string, visit func(string, string, time.Time) error) error {
	var reader io.ReadCloser
	if path == "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
		if err != nil {
			return err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			return fmt.Errorf("GTFS download: %s", resp.Status)
		}
		reader = resp.Body
	} else {
		// Only the local CLI supplies a path. Keep the final component
		// inside the directory selected by the operator.
		file, err := os.OpenInRoot(filepath.Dir(path), filepath.Base(path))
		if err != nil {
			return err
		}
		reader = file
	}
	defer func() { _ = reader.Close() }()
	tmp, err := os.CreateTemp("", "metro-*.zip")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, digest), io.LimitReader(reader, maxBytes+1))
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if n > maxBytes {
		return fmt.Errorf("GTFS archive exceeds %d bytes", maxBytes)
	}
	return visit(tmp.Name(), fmt.Sprintf("%x", digest.Sum(nil)), time.Now().UTC())
}

func Stage(ctx context.Context, path string, date time.Time) (Feed, error) {
	var f Feed
	err := withArchive(ctx, path, func(file, hash string, at time.Time) error {
		var err error
		f, err = metroDay(file, hash, at, date)
		return err
	})
	return f, err
}

func metroDay(file, hash string, at, date time.Time) (Feed, error) {
	data, err := metrofeed.Parse(file, date)
	if err != nil {
		return Feed{}, err
	}
	loc, err := time.LoadLocation("Europe/Sofia")
	if err != nil {
		return Feed{}, err
	}
	return Feed{Data: data, Day: date.In(loc).Format(time.DateOnly), Retrieved: at, SHA256: hash}, nil
}

type transactionStarter interface {
	Begin(context.Context) (pgx.Tx, error)
}

// Reserve one pooled session across parsing, with no transaction held during
// HTTP. On a rolling restart both pods may see the same missing service day.
// Keep manual operator rollback independent of this scheduler-only lock.
func claimRefresh(ctx context.Context, db *pgxpool.Pool) (*pgxpool.Conn, error) {
	c, err := db.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	var claimed bool
	if err = c.QueryRow(ctx, `SELECT pg_try_advisory_lock(761709,66)`).Scan(&claimed); err != nil {
		// If we lost the reply, close the session rather than pool a held lock.
		_ = c.Hijack().Close(context.Background())
		return nil, err
	}
	if !claimed {
		c.Release()
		return nil, nil
	}
	return c, nil
}

func releaseRefresh(c *pgxpool.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var unlocked bool
	if err := c.QueryRow(ctx, `SELECT pg_advisory_unlock(761709,66)`).Scan(&unlocked); err != nil || !unlocked {
		_ = c.Hijack().Close(ctx)
		return
	}
	c.Release()
}

var errCollectorsBusy = errors.New("concurrent property collectors, deferring GTFS for five minutes")

func refreshDue(ctx context.Context, db *pgxpool.Conn) (bool, bool, error) {
	var metroDue, surfaceDue, busy bool
	err := db.QueryRow(ctx, `SELECT
	 (SELECT NOT paused AND (s.service_date IS NULL OR s.service_date < (now() AT TIME ZONE 'Europe/Sofia')::date)
	  FROM metro_publication p LEFT JOIN metro_snapshots s ON s.id=p.active),
	 (SELECT NOT paused AND (s.service_hours IS NULL OR s.service_date < (now() AT TIME ZONE 'Europe/Sofia')::date)
	  FROM surface_publication p LEFT JOIN surface_snapshots s ON s.id=p.active),
	 (SELECT count(*)>1 FROM ingestion_runs WHERE status='running' AND mode='collect'
	  AND started_at>now()-interval '95 minutes')`).Scan(&metroDue, &surfaceDue, &busy)
	if busy && (metroDue || surfaceDue) && err == nil {
		return false, false, errCollectorsBusy
	}
	return metroDue, surfaceDue, err
}

func refresh(ctx context.Context, pool *pgxpool.Pool, log *zap.Logger) error {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	db, err := claimRefresh(ctx, pool)
	if err != nil || db == nil {
		return err
	}
	defer releaseRefresh(db)
	metroDue, surfaceDue, err := refreshDue(ctx, db)
	if err != nil || (!metroDue && !surfaceDue) {
		return err
	}
	// Reuse a single download. A topology change or a failed validation on
	// one network must not suppress a valid update for the other.
	return withArchive(ctx, "", func(file, hash string, at time.Time) error {
		var metroErr, surfaceErr error
		if metroDue {
			var service Feed
			service, metroErr = metroDay(file, hash, at, at)
			if metroErr == nil {
				metroErr = Publish(ctx, db, service)
			}
			if metroErr == nil {
				log.Info("published metro service", zap.String("day", service.Day), zap.String("sha256", hash))
			}
		}
		if surfaceDue {
			var service SurfaceFeed
			service, surfaceErr = surfaceFeed(file, hash, at, at)
			if surfaceErr == nil {
				surfaceErr = PublishSurface(ctx, db, service)
			}
			if surfaceErr == nil {
				log.Info("published surface service", zap.String("day", service.ServiceDate), zap.String("sha256", hash))
			}
		}
		return errors.Join(metroErr, surfaceErr)
	})
}

// Keep the initial startup check. Subsequent checks at :13 avoid the
// scheduled property launches at :00, :05 and :20 in both Sofia and UTC.
// No host timezone assumptions, including across daylight-saving changes.
func nextRefresh(now time.Time) time.Duration {
	target := now.UTC().Truncate(time.Hour).Add(13 * time.Minute)
	if !target.After(now) {
		target = target.Add(time.Hour)
	}
	return target.Sub(now)
}

// Run downloads once per Sofia calendar day. Failure leaves the previous
// publication active. Each network advances independently.
func Run(ctx context.Context, db *pgxpool.Pool, log *zap.Logger) {
	for {
		err := refresh(ctx, db, log)
		wait := nextRefresh(time.Now())
		if errors.Is(err, errCollectorsBusy) {
			log.Info(err.Error())
			wait = 5 * time.Minute
		} else if err != nil {
			log.Warn("GTFS refresh failed", zap.Error(err))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}
