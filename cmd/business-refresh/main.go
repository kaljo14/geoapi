// Command business-refresh validates reviewed observations against a local map.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
)

type result struct {
	Mode        string         `json:"mode"`
	FileSHA256  string         `json:"file_sha256"`
	RefreshRows int            `json:"refresh_rows"`
	Excluded    int            `json:"excluded_inserts"`
	Current     int            `json:"already_current"`
	Pending     int            `json:"would_update"`
	Applied     int            `json:"updated"`
	Categories  map[string]int `json:"changes_by_category"`
}

func localConfig(raw string) (*pgx.ConnConfig, error) {
	if raw == "" {
		return nil, errors.New("set BUSINESS_REFRESH_DATABASE_URL for a local database")
	}
	c, err := pgx.ParseConfig(raw)
	if err != nil || !net.ParseIP(c.Host).IsLoopback() {
		return nil, errors.New("expected a single loopback database address such as 127.0.0.1")
	}
	for _, fallback := range c.Fallbacks {
		if fallback.Host != c.Host || fallback.Port != c.Port {
			return nil, errors.New("unexpected fallback database")
		}
	}
	c.RuntimeParams["timezone"] = "UTC"
	c.RuntimeParams["search_path"] = "public"
	return c, nil
}

func refresh(ctx context.Context, db *pgx.Conn, b batch, approval string) (result, error) {
	r := result{Mode: "preview", FileSHA256: b.sha, RefreshRows: len(b.rows), Excluded: b.excluded, Categories: map[string]int{}}
	options := pgx.TxOptions{IsoLevel: pgx.Serializable, AccessMode: pgx.ReadOnly}
	if approval != "" {
		if approval != b.sha {
			return result{}, errors.New("file differs from reviewed digest")
		}
		options.AccessMode = pgx.ReadWrite
		r.Mode = "apply"
	}
	err := pgx.BeginTxFunc(ctx, db, options, func(tx pgx.Tx) error {
		for _, o := range b.rows {
			var current, timeMatches, conflict bool
			err := tx.QueryRow(ctx, `SELECT p.scraped_at=$4, p.scraped_at=$5,
 EXISTS(SELECT FROM business_observations b WHERE b.issuer=$6 AND b.source_reference=$7 AND b.place_id<>p.place_id)
 FROM places p WHERE p.place_id=$1 AND p.name=$2 AND p.category=$3
 AND p.business_status='OPERATIONAL' AND p.scraped_at IS NOT NULL`,
				o.id, o.name, o.category, o.seen, o.old, o.issuer, o.reference).Scan(&current, &timeMatches, &conflict)
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				return fmt.Errorf("%s: no matching operational place", o.id)
			case err != nil:
				return err
			case conflict:
				return fmt.Errorf("%s: source reference already belongs to another place", o.id)
			case current:
				r.Current++
				continue
			case !timeMatches:
				return fmt.Errorf("%s: stale old_seen", o.id)
			}
			r.Categories[o.category]++
			if approval == "" {
				r.Pending++
				continue
			}
			// Edit only the verified clock. Any failure rolls back the full file.
			tag, err := tx.Exec(ctx, `WITH changed AS (
 UPDATE places SET scraped_at=$3 WHERE place_id=$1 AND scraped_at=$2 AND scraped_at<$3
 RETURNING place_id,name,category
)
INSERT INTO business_observations(place_id,name,category,previous_at,observed_at,issuer,source_url,
 source_reference,evidence,metres,corroboration,file_sha256)
 SELECT place_id,name,category,$2,$3,$4,$5,$6,$7,$8,nullif($9,''),$10 FROM changed`,
				o.id, o.old, o.seen, o.issuer, o.source, o.reference, o.evidence, o.metres, o.corroboration, b.sha)
			if err != nil {
				return fmt.Errorf("%s: %w", o.id, err)
			}
			if tag.RowsAffected() != 1 {
				return fmt.Errorf("%s: refresh conflict", o.id)
			}
			r.Applied++
		}
		return nil
	})
	if err != nil {
		return result{}, err
	}
	return r, nil
}

func run() error {
	path := flag.String("file", "", "reviewed observations CSV")
	approval := flag.String("apply", "", "apply this exact previewed file SHA-256 (default read-only)")
	flag.Parse()
	if *path == "" || flag.NArg() != 0 {
		return errors.New("use -file observations.csv")
	}
	f, err := os.Open(*path)
	if err != nil {
		return err
	}
	b, err := readBatch(f, time.Now())
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	cfg, err := localConfig(os.Getenv("BUSINESS_REFRESH_DATABASE_URL"))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	db, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close(context.Background()) }()
	report, err := refresh(ctx, db, b, *approval)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(report)
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
