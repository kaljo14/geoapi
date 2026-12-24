// Command metro verifies a Sofia GTFS feed, publishes it, or manages rollback.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/neofyis/geopulse/internal/metro"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	path := flag.String("file", "", "local static GTFS ZIP (default: download from Sofia Traffic)")
	day := flag.String("day", "", "Sofia service date YYYY-MM-DD (default: today)")
	action := flag.String("action", "verify", "verify, publish, rollback, resume")
	flag.Parse()
	if flag.NArg() != 0 {
		return fmt.Errorf("unexpected positional argument")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	var f metro.Feed
	switch *action {
	case "verify", "publish":
		now := time.Now()
		loc, err := time.LoadLocation("Europe/Sofia")
		if err != nil {
			return err
		}
		date := now.In(loc)
		if *day != "" {
			date, err = time.ParseInLocation(time.DateOnly, *day, loc)
			if err != nil {
				return err
			}
		}
		if *action == "publish" && date.After(now) {
			return fmt.Errorf("cannot publish future service")
		}
		f, err = metro.Stage(ctx, *path, date)
		if err != nil {
			return err
		}
		fmt.Printf("Verified %s GTFS %s · %d line/stops · %d shapes · sha256 %s\n", f.Day, f.Data.Version, len(f.Data.Stops), len(f.Data.Shapes), f.SHA256)
		if *action == "verify" {
			return nil
		}
	case "rollback", "resume":
		if *path != "" || *day != "" {
			return fmt.Errorf("unexpected feed options")
		}
	default:
		return fmt.Errorf("unknown action %q", *action)
	}
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return fmt.Errorf("DATABASE_URL required")
	}
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		return err
	}
	defer db.Close()
	switch *action {
	case "rollback":
		return metro.Rollback(ctx, db)
	case "resume":
		_, err = db.Exec(ctx, "UPDATE metro_publication SET paused=false")
		return err
	default:
		return metro.Publish(ctx, db, f)
	}
}
