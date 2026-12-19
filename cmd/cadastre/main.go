// Command cadastre publishes normalized output from my-map/local/import_cadastre.py.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/neofyis/geopulse/internal/cliinput"
)

func main() {
	version := flag.String("version", "", "dataset version")
	input := flag.String("file", "", "normalized cadastre GeoJSON")
	source := flag.String("source", "", "source attribution to display")
	date := flag.String("date", "", "dataset effective date (YYYY-MM-DD)")
	activate := flag.Bool("activate", false, "reactivate a previously imported version")
	review := flag.Bool("review", false, "write a CSV of current rental match candidates to stdout")
	flag.Parse()
	if *review && (*version != "" || *input != "" || *source != "" || *date != "" || *activate) {
		log.Fatal("use -review by itself")
	}
	if err := run(*version, *input, *source, *date, *activate, *review); err != nil {
		log.Fatal(err)
	}
	if !*review {
		fmt.Printf("Active cadastre dataset: %s\n", *version)
	}
}

func run(version, input, source, date string, activate, review bool) error {
	if !review && (strings.TrimSpace(version) == "" || len(version) > 128) {
		return errors.New("provide a dataset version of at most 128 bytes")
	}
	if activate && (input != "" || source != "" || date != "") {
		return errors.New("use only -version with -activate")
	}
	var data []byte
	var effectiveDate time.Time
	if !activate && !review {
		if input == "" || strings.TrimSpace(source) == "" {
			return errors.New("provide -file, -source and -date for an import")
		}
		var err error
		effectiveDate, err = time.Parse(time.DateOnly, date)
		if err != nil {
			return errors.New("provide an effective date in YYYY-MM-DD format")
		}
		file, err := cliinput.Open(input)
		if err != nil {
			return err
		}
		data, err = io.ReadAll(file)
		err = errors.Join(err, file.Close())
		if err != nil {
			return err
		}
		var collection struct {
			Type     string            `json:"type"`
			Features []json.RawMessage `json:"features"`
		}
		if json.Unmarshal(data, &collection) != nil || collection.Type != "FeatureCollection" || len(collection.Features) == 0 {
			return errors.New("expected a nonempty normalized FeatureCollection")
		}
	}
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		return errors.New("DATABASE_URL is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		return errors.New("connect to cadastre database failed")
	}
	defer func() { _ = conn.Close(ctx) }()
	if review {
		return writeReview(ctx, conn, os.Stdout)
	}
	return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if !activate {
			if err := importDataset(ctx, tx, version, source, effectiveDate, data); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO cadastre_current (dataset_id) VALUES ($1)
ON CONFLICT (singleton) DO UPDATE SET dataset_id = EXCLUDED.dataset_id`, version)
		return err
	})
}

func importDataset(ctx context.Context, tx pgx.Tx, version, source string, date time.Time, data []byte) error {
	if _, err := tx.Exec(ctx, `INSERT INTO cadastre_datasets VALUES ($1, $2, $3)`, version, source, date); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO cadastre_buildings (dataset_id, building_id, address, geom)
SELECT $1, feature->'properties'->>'building_id', feature->'properties'->>'address',
       ST_Multi(ST_GeomFromGeoJSON(feature->'geometry'))
FROM jsonb_array_elements($2::jsonb->'features') AS f(feature)`, version, data); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO cadastre_units (dataset_id, building_id, unit_id, kind, entrance, floor, number, area)
SELECT $1, feature->'properties'->>'building_id', unit.id, unit.kind, unit.entrance, unit.floor, unit.number, unit.area
FROM jsonb_array_elements($2::jsonb->'features') AS f(feature)
CROSS JOIN LATERAL jsonb_to_recordset(feature->'properties'->'units')
AS unit(id text, kind text, entrance text, floor text, number text, area numeric)`, version, data)
	return err
}
