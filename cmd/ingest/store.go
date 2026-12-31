package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

type counts struct {
	Total     int    `json:"total"`
	Unplaced  int    `json:"unplaced"`
	Compared  bool   `json:"compared"`
	New       int    `json:"new"`
	Changed   int    `json:"changed"`
	Missing   int    `json:"missing"`
	Withdrawn int    `json:"withdrawn"`
	Relisted  int    `json:"relisted"`
	Status    string `json:"status"`
}

func summary(s *scan) counts {
	c := counts{Total: s.Total, Status: "validated"}
	for _, o := range s.Rows {
		if o.Lat == nil {
			c.Unplaced++
		}
	}
	return c
}

var errScanValidation = errors.New("invalid collector output")

// Keep portal text, ad identifiers and stderr out of ingestion_runs. Only
// the city Imot command has this exit protocol (scraper/scrape_imot.py).
func (p portal) failureCode(err error) string {
	if errors.Is(err, errScanValidation) {
		return "scan_validation"
	}
	var failure *exec.ExitError
	if (p == imot || p == imotSale) && errors.As(err, &failure) {
		switch failure.ExitCode() {
		case 40:
			return "imot_access"
		case 41:
			return "imot_throttled"
		case 42:
			return "imot_fetch"
		case 43:
			return "imot_catalogue_moved"
		case 44:
			return "imot_coverage"
		case 45:
			return "imot_price_format"
		case 46:
			return "imot_scope"
		case 47:
			return "imot_format"
		}
	}
	return "collection_or_validation"
}

// A session lock covers collection too. A disconnected worker releases it automatically.
func (p portal) process(ctx context.Context, db *pgx.Conn, mode string, apply bool, load func() (*scan, error)) (result counts, err error) {
	scope := digest([]byte(p.search))
	var locked bool
	if err = db.QueryRow(ctx, "SELECT pg_try_advisory_lock(hashtextextended($1,0))", scope).Scan(&locked); err != nil {
		return
	}
	if !locked {
		return result, errors.New("source busy")
	}
	defer func() {
		_, unlockErr := db.Exec(context.Background(), "SELECT pg_advisory_unlock(hashtextextended($1,0))", scope)
		err = errors.Join(err, unlockErr)
	}()
	var run string
	if apply {
		_, err = db.Exec(ctx, `UPDATE ingestion_runs SET status='failed',ended_at=now(),error_code='worker_lost'
 WHERE source=$2 AND scope_hash=$1 AND status='running'`, scope, p.key)
		if err != nil {
			return
		}
		err = db.QueryRow(ctx, `INSERT INTO ingestion_runs(source,scope_hash,mode,parser_version,status)
 SELECT source,$1,$2,parser_version,'running' FROM sources
 WHERE source=$5 AND allowed_scope=$3 AND parser_version=$4 RETURNING id::text`, scope, mode, p.search, p.version, p.key).Scan(&run)
		if err != nil {
			return
		}
		defer func() {
			if err != nil {
				cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_, e := db.Exec(cleanup, `UPDATE ingestion_runs SET status='failed',ended_at=now(),error_code=$2
 WHERE id=$1 AND status='running'`, run, result.Status)
				err = errors.Join(err, e)
			}
		}()
	}
	result.Status = "collection_or_validation"
	s, err := load()
	if err != nil {
		if mode == "collect" {
			result.Status = p.failureCode(err)
		}
		return
	}
	result = summary(s)
	result.Status = "publication"
	if apply {
		_, err = db.Exec(ctx, `UPDATE ingestion_runs SET observed_at=$2,page_counts=$3,content_hash=$4 WHERE id=$1`, run, s.Observed, s.Pages, s.Hash)
		if err != nil {
			return
		}
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return
	}
	defer func() {
		if rollbackErr := tx.Rollback(context.Background()); !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			err = errors.Join(err, rollbackErr)
		}
	}()
	var cursor *time.Time
	var previous int
	var hash string
	err = tx.QueryRow(ctx, `SELECT last_successful_cursor,coalesce((counts->>'total')::int,0),coalesce(content_hash,'')
 FROM sources s LEFT JOIN ingestion_runs r ON r.source=s.source
 AND (r.scope_hash=$1 OR (s.source='address_sale' AND r.scope_hash=$5))
 AND r.observed_at=s.last_successful_cursor AND r.status='complete'
 WHERE s.source=$4 AND s.allowed_scope=$2 AND s.parser_version=$3`, scope, p.search, p.version, p.key,
		// Keep the apartment baseline for the first expanded Address scan.
		digest([]byte("https://address.bg/sale/sofia/l4451?estateTypes=2,3,4,5,12,17,18"))).Scan(&cursor, &previous, &hash)
	if err != nil {
		return
	}
	if cursor != nil && !s.Observed.After(*cursor) {
		if cursor.Equal(s.Observed) && hash != s.Hash {
			return result, errors.New("conflicting snapshot at same time")
		}
		result.Status = "superseded"
	} else {
		if 10*s.Total < 7*previous {
			result.Status = "count_drop"
			return result, errors.New("over 30% count drop requires review")
		}
		if err = project(ctx, tx, s, run, &result, p.key); err != nil {
			return
		}
		result.Status = "complete"
		if apply {
			_, err = tx.Exec(ctx, "UPDATE sources SET last_successful_cursor=$1 WHERE source=$2", s.Observed, p.key)
			if err != nil {
				return
			}
		}
	}
	if !apply {
		if result.Status == "complete" {
			result.Status = "preview"
		}
		return result, nil
	}
	_, err = tx.Exec(ctx, `UPDATE ingestion_runs SET status=$2,counts=$3,artifact_ref=nullif($4,''),ended_at=clock_timestamp() WHERE id=$1`, run, result.Status, result, s.ArtifactRef)
	if err != nil {
		return
	}
	err = tx.Commit(ctx)
	return
}

type current struct {
	obs                    int64
	data                   []byte
	hash, lifecycle, cover string
	photos                 []string
	reposts                []string
	misses                 int
	since                  *time.Time
}

func event(ctx context.Context, tx pgx.Tx, id int64, run, kind string, old, next []byte) error {
	_, err := tx.Exec(ctx, `INSERT INTO offer_events(observation_id,run_id,transition,old_values,new_values)
 VALUES ($1,$2,$3,$4,$5)`, id, run, kind, old, next)
	return err
}

func project(ctx context.Context, tx pgx.Tx, s *scan, run string, c *counts, source string) error {
	if len(s.Rows) != s.Total {
		return errors.New("scan membership count mismatch")
	}
	rows, err := tx.Query(ctx, `SELECT o.external_id,o.current_observation,b.fields - 'image_urls' - 'image_url' - 'reposts',b.content_hash,o.lifecycle,o.missing_count,o.missing_since,
 coalesce(b.fields->>'image_url',''),coalesce(b.fields->'image_urls','[]'::jsonb),coalesce(b.fields->'reposts','[]'::jsonb)
 FROM offers o JOIN offer_observations b ON b.id=o.current_observation WHERE o.source=$1`, source)
	if err != nil {
		return err
	}
	prior := map[string]current{}
	for rows.Next() {
		var id string
		var p current
		if err = rows.Scan(&id, &p.obs, &p.data, &p.hash, &p.lifecycle, &p.misses, &p.since, &p.cover, &p.photos, &p.reposts); err != nil {
			rows.Close()
			return err
		}
		prior[id] = p
	}
	if err = rows.Err(); err != nil {
		return err
	}
	c.Compared = true
	var unchanged []string
	for _, o := range s.Rows {
		key := strconv.FormatInt(o.ID, 10)
		prev, found := prior[key]
		delete(prior, key)
		// Store photos and repost links on the observation, outside business hashes and event snapshots.
		sameMedia := o.ImageURL == prev.cover && slices.Equal(o.ImageURLs, prev.photos) && slices.Equal(o.Reposts, prev.reposts)
		fields, _ := json.Marshal(o)
		data := fields
		if o.ImageURL != "" || len(o.Reposts) > 0 {
			o.Reposts = nil
			o.ImageURL = ""
			o.ImageURLs = nil
			data, _ = json.Marshal(o)
		}
		hash := digest(data)
		var changes []string
		if !found {
			c.New++
			changes = append(changes, "new")
		} else {
			if prev.lifecycle == "withdrawn" {
				c.Relisted++
				changes = append(changes, "relisted")
			}
			if hash != prev.hash {
				c.Changed++
				var old observation
				if err = json.Unmarshal(prev.data, &old); err != nil {
					return err
				}
				if !equalPrice(old.Price, o.Price) || !equalPrice(old.PriceUSD, o.PriceUSD) {
					changes = append(changes, "price_changed")
				}
				old.Price, old.PriceUSD, old.Currency = o.Price, o.PriceUSD, o.Currency
				rest, _ := json.Marshal(old)
				if digest(rest) != hash {
					changes = append(changes, "terms_changed")
				}
			}
		}
		if run == "" {
			continue
		}
		// Reuse identical Imot snapshots. Keep the last-seen clock and
		// missing counters current without copying 50k observations per cycle.
		if (source == imot.key || source == imotSale.key || source == imotOblast.key) && found && prev.lifecycle == "active" && prev.hash == hash && sameMedia {
			unchanged = append(unchanged, key)
			continue
		}
		quality := "approximate"
		if o.Lat == nil {
			quality = "unknown"
			if o.District != nil {
				quality = "neighborhood"
			}
		}
		var obs int64
		err = tx.QueryRow(ctx, `INSERT INTO offer_observations(run_id,source,external_id,observed_at,canonical_url,fields,content_hash,geo_source,quality)
 VALUES ($1,$9,$2,$3,$4,$5,$6,$7,$8) RETURNING id`, run, key, s.Observed, o.URL, fields, hash, o.Geo, quality, source).Scan(&obs)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO offers(source,external_id,first_seen,last_seen,last_changed,last_complete_run,lifecycle,current_observation,location)
 VALUES ($8,$1,$2,$2,$2,$3,'active',$4,ST_SetSRID(ST_MakePoint($5::float8,$6::float8),4326))
 ON CONFLICT(source,external_id) DO UPDATE SET last_seen=$2,last_complete_run=$3,current_observation=$4,
 location=excluded.location,lifecycle='active',missing_count=0,missing_since=NULL,
 last_changed=CASE WHEN $7 THEN excluded.last_changed ELSE offers.last_changed END`, key, s.Observed, run, obs, o.Lng, o.Lat, len(changes) > 0, source)
		if err != nil {
			return fmt.Errorf("publish offer: %w", err)
		}
		for _, kind := range changes {
			if err = event(ctx, tx, obs, run, kind, prev.data, data); err != nil {
				return err
			}
		}
	}
	if len(unchanged) > 0 {
		// Record only ads actually seen in this scan. Misses also advance
		// last_complete_run, so it cannot identify membership after the fact.
		// Verify each reference against the same source and ad, and require
		// direct observations plus reused IDs to cover the manifest exactly.
		// Join the ID set once. Combining ANY(large_array) with the history
		// joins can make Postgres rescan the array for every past observation.
		// A failed check aborts this transaction, including the clock updates.
		tag, err := tx.Exec(ctx, `WITH refreshed AS (
 UPDATE offers o SET last_seen=$1,last_complete_run=$2,missing_count=0,missing_since=NULL
 FROM unnest($4::text[]) AS seen(external_id)
 WHERE o.source=$3 AND o.external_id=seen.external_id AND o.lifecycle='active'
 RETURNING o.current_observation,o.external_id
)
INSERT INTO scan_reused_observations(run_id,observation_ids)
 SELECT $2,array_agg(f.current_observation ORDER BY f.current_observation)
 FROM refreshed f
 JOIN offer_observations b ON b.id=f.current_observation AND b.external_id=f.external_id
 JOIN ingestion_runs r ON r.id=b.run_id AND r.observed_at=b.observed_at
 WHERE b.source=$3 AND r.source=$3 AND r.status='complete' AND r.observed_at<$1
 HAVING count(*)=cardinality($4::text[])
    AND count(*)+(SELECT count(*) FROM offer_observations WHERE run_id=$2)=$5`,
			s.Observed, run, source, unchanged, s.Total)
		if err != nil {
			return fmt.Errorf("record Imot scan membership: %w", err)
		}
		if tag.RowsAffected() != 1 {
			return errors.New("incomplete Imot refresh")
		}
	}
	for key, p := range prior {
		if p.lifecycle != "active" {
			continue
		}
		c.Missing++
		withdraw := p.misses >= 2 && p.since != nil && s.Observed.Sub(*p.since) >= 24*time.Hour
		if withdraw {
			c.Withdrawn++
		}
		if run == "" {
			continue
		}
		_, err = tx.Exec(ctx, `UPDATE offers SET missing_count=missing_count+1,missing_since=coalesce(missing_since,$2),
 last_complete_run=$3,lifecycle=CASE WHEN $4 THEN 'withdrawn' ELSE lifecycle END,
 last_changed=CASE WHEN $4 THEN $2 ELSE last_changed END WHERE source=$5 AND external_id=$1`, key, s.Observed, run, withdraw, source)
		if err != nil {
			return err
		}
		if withdraw {
			if err = event(ctx, tx, p.obs, run, "withdrawn", p.data, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func equalPrice(a, b *string) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }
