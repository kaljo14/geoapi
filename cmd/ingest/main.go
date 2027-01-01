// Command ingest collects Sofia listings or replays complete local scans.
package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/jackc/pgx/v5"
	"github.com/neofyis/geopulse/internal/cliinput"
)

func main() {
	root, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if (len(os.Args) == 2 || len(os.Args) == 3) && os.Args[1] == "schedule-local" && os.Getenv("LOCAL_MAP") == "1" {
		source := "address"
		if len(os.Args) == 3 {
			source = os.Args[2]
		}
		if _, ok := portals[source]; !ok {
			fmt.Fprintln(os.Stderr, "unknown portal")
			os.Exit(1)
		}
		fmt.Println("Scheduling", source)
		sofia, err := time.LoadLocation("Europe/Sofia")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		next := nextScan
		if portals[source].sale() {
			next = nextSaleScan
		}
		schedule(root, func(now time.Time) time.Time { return next(now.In(sofia)) }, func(ctx context.Context) error {
			return run(ctx, []string{"collect", "--source", source, "--local-compose", "--live", "--apply"})
		})
		return
	}
	ctx, cancel := context.WithTimeout(root, 90*time.Minute)
	defer cancel()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// Offset sale requests from weekday listing scans. Use elapsed hours across DST.
func nextSaleScan(now time.Time) time.Time {
	return now.Add(-20 * time.Minute).Truncate(3 * time.Hour).Add(3*time.Hour + 20*time.Minute)
}

// Use local calendar days so weekend clock changes preserve Sofia working hours.
func nextScan(now time.Time) time.Time {
	for day := now; ; day = day.AddDate(0, 0, 1) {
		if day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
			continue
		}
		for _, hour := range []int{9, 12, 15} {
			slot := time.Date(day.Year(), day.Month(), day.Day(), hour, 0, 0, 0, day.Location())
			if slot.After(now) {
				return slot
			}
		}
	}
}

func schedule(ctx context.Context, next func(time.Time) time.Time, collect func(context.Context) error) {
	for ctx.Err() == nil {
		slot := next(time.Now())
		fmt.Println("Next listing scan", slot.Format(time.RFC3339))
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(slot)):
		}
		// Never replay stale slots when the host resumes from sleep.
		if late := time.Since(slot); late < 0 || late >= 5*time.Minute {
			continue
		}
		scan, cancel := context.WithTimeout(ctx, 90*time.Minute)
		err := collect(scan)
		cancel()
		if err != nil {
			fmt.Fprintln(os.Stderr, "listing scan failed:", err)
		}
	}
}

// Sales run around the clock. Rental publication remains limited to Sofia business hours.
func (p portal) publicationAllowed(sofia time.Time) bool {
	return p.sale() || (sofia.Weekday() >= time.Monday && sofia.Weekday() <= time.Friday &&
		sofia.Hour() >= 9 && sofia.Hour() < 18)
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 || (args[0] != "collect" && args[0] != "replay") {
		return errors.New("usage: ingest collect --live | replay --file PATH")
	}
	mode := args[0]
	f := flag.NewFlagSet(mode, flag.ContinueOnError)
	source := f.String("source", "address", "listing portal")
	file := f.String("file", "", "complete JSONL scan for replay")
	live := f.Bool("live", false, "fetch portal after checking permission")
	shadow := f.Bool("shadow", false, "compare live results to the map using a read-only database role")
	publish := f.Bool("publish", false, "publish a scheduled live scan with the rental publisher role")
	local := f.Bool("local-compose", false, "collect into the local map Compose database")
	port := f.Uint("disposable-port", 0, "local ingest_disposable PostGIS port")
	apply := f.Bool("apply", false, "publish into the selected database")
	dry := f.Bool("dry-run", false, "validate only (default)")
	python := f.String("python", "python3", "Python interpreter with scraper requirements")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	p, ok := portals[*source]
	if *publish && (*shadow || *local || *port != 0 || !*apply || *dry || mode != "collect" || !*live || os.Getenv("RENTAL_PUBLISH_URL") == "") {
		return errors.New("publication requires a dedicated live target and explicit apply")
	}
	if *shadow && (*apply || *local || *port != 0 || mode != "collect" || os.Getenv("SHADOW_DATABASE_URL") == "") {
		return errors.New("shadow comparison requires a dedicated database and excludes all write targets")
	}
	if f.NArg() != 0 || !ok || *port > 65535 || (*apply && (*dry || (*port == 0 && !*local && !*publish))) || (*local && (*port != 0 || mode != "collect" || os.Getenv("LOCAL_MAP") != "1")) ||
		(mode == "collect" && (!*live || *file != "")) || (mode == "replay" && (*live || *file == "")) {
		return errors.New("invalid options: collect requires --live, replay requires --file, --apply requires a dedicated target and excludes --dry-run")
	}
	if !p.sale() && p != imot {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 27*time.Minute)
		defer cancel()
	}
	var db *pgx.Conn
	load := func() (*scan, error) {
		if mode == "replay" {
			r, err := cliinput.Open(*file)
			if err != nil {
				return nil, err
			}
			if strings.HasSuffix(*file, ".gz") {
				compressed, err := gzip.NewReader(r)
				if err != nil {
					return nil, errors.Join(err, r.Close())
				}
				s, parseErr := p.parse(compressed)
				return s, errors.Join(parseErr, compressed.Close(), r.Close())
			}
			s, parseErr := p.parse(r)
			return s, errors.Join(parseErr, r.Close())
		}
		var cmd *exec.Cmd
		switch *python {
		case "python3":
			cmd = exec.CommandContext(ctx, "python3", "-B")
		case "scraper/.venv/bin/python":
			cmd = exec.CommandContext(ctx, "scraper/.venv/bin/python", "-B")
		default:
			return nil, errors.New("use python3 or scraper/.venv/bin/python")
		}
		// Only fixed portal commands can run, even when the source comes from a scheduler.
		switch p {
		case addressOblast, bgOblast, homeOblast, imotiOblast, imotOblast:
			cmd.Args = append(cmd.Args, "scraper/scrape_oblast.py", "--live", p.key)
		case address, bulgarian, home2u, imot, imoti:
			cmd.Args = append(cmd.Args, "scraper/scrape_"+p.key+".py", "--live")
		case imotSale:
			cmd.Args = append(cmd.Args, "scraper/scrape_imot.py", "--live", "--sale")
		case imotiSale:
			cmd.Args = append(cmd.Args, "scraper/scrape_imoti.py", "--live", "--sale")
		case addressSale, bgSale, homeSale:
			cmd.Args = append(cmd.Args, "scraper/scrape_sales.py", "--live", p.key)
		default:
			return nil, errors.New("unsupported portal")
		}
		var output bytes.Buffer
		cmd.Stdout = &output
		stderr, err := cmd.StderrPipe()
		if err != nil {
			return nil, err
		}
		if err = cmd.Start(); err != nil {
			return nil, err
		}
		logs := bufio.NewReader(stderr)
		for {
			line, readErr := logs.ReadString('\n')
			fmt.Fprint(os.Stderr, line)
			if *apply && strings.HasPrefix(line, "scan-progress ") {
				p.progress(ctx, db, line)
			}
			if readErr != nil {
				break
			}
		}
		err = cmd.Wait()
		if err != nil {
			return nil, fmt.Errorf("collector failed: %w", err)
		}
		s, err := p.parse(bytes.NewReader(output.Bytes()))
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errScanValidation, err)
		}
		if dir := os.Getenv("INGEST_ARCHIVE_DIR"); *local && *apply && dir != "" {
			s.ArtifactRef, err = archiveScan(dir, p.key, output.Bytes())
			if err != nil {
				return nil, fmt.Errorf("archive validated scan: %w", err)
			}
		}
		return s, nil
	}
	var result counts
	if *port == 0 && !*local && !*shadow && !*publish {
		s, err := load()
		if err != nil {
			return err
		}
		result = summary(s)
	} else {
		var err error
		if *publish {
			loc, e := time.LoadLocation("Europe/Sofia")
			if e != nil {
				return e
			}
			now := time.Now().In(loc)
			if !p.publicationAllowed(now) {
				return errors.New("outside Sofia business hours")
			}
			db, err = pgx.Connect(ctx, os.Getenv("RENTAL_PUBLISH_URL"))
			if err != nil {
				return errors.New("publisher database unavailable")
			}
			var allowed bool
			if err = db.QueryRow(ctx, "SELECT current_user='rental_publisher' AND current_database()='geopulse'").Scan(&allowed); err != nil || !allowed {
				_ = db.Close(ctx)
				return errors.New("unexpected listing publication target")
			}
		} else if *shadow {
			db, err = pgx.Connect(ctx, os.Getenv("SHADOW_DATABASE_URL"))
			if err != nil {
				return errors.New("shadow database unavailable")
			}
			if _, err = db.Exec(ctx, "SET default_transaction_read_only = on"); err != nil {
				_ = db.Close(ctx)
				return err
			}
		} else if *local {
			db, err = pgx.Connect(ctx, "postgres://postgres@database:5432/geopulse?sslmode=disable")
		} else {
			db, err = connect(ctx, *port)
		}
		if err != nil {
			return err
		}
		defer func() { _ = db.Close(context.Background()) }()
		result, err = p.process(ctx, db, mode, *apply, load)
		if err != nil {
			return err
		}
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}

func connect(ctx context.Context, port uint) (*pgx.Conn, error) {
	cfg, err := pgx.ParseConfig(fmt.Sprintf("postgres://postgres@127.0.0.1:%d/ingest_disposable?sslmode=disable", port))
	if err != nil {
		return nil, err
	}
	cfg.Fallbacks = nil
	cfg.RuntimeParams = map[string]string{"search_path": "public", "timezone": "UTC"}
	db, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	var ok bool
	if err = db.QueryRow(ctx, "SELECT current_database()='ingest_disposable' AND shobj_description(oid,'pg_database')='geopulse-disposable' FROM pg_database WHERE datname=current_database()").Scan(&ok); err != nil || !ok {
		_ = db.Close(ctx)
		return nil, errors.New("expected marked disposable database")
	}
	return db, nil
}

// The source lock is held for the lifetime of the collector. Publication
// replaces temporary progress with final counts in the same run.
func (p portal) progress(ctx context.Context, db *pgx.Conn, line string) {
	var phase string
	var done, total int
	if _, err := fmt.Sscanf(line, "scan-progress %s %d %d", &phase, &done, &total); err != nil {
		return
	}
	switch phase {
	case "pages", "districts", "waiting", "recovering", "retrying":
	default:
		return
	}
	_, err := db.Exec(ctx, `UPDATE ingestion_runs SET counts=jsonb_build_object(
		'phase',$3::text,'done',$4::int,'expected',$5::int)
		WHERE source=$1 AND scope_hash=$2 AND status='running'`,
		p.key, digest([]byte(p.search)), phase, done, total)
	if err != nil {
		fmt.Fprintln(os.Stderr, "could not record scan progress:", err)
	}
}
