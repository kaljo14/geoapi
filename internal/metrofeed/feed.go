// Package metrofeed extracts a reviewed Sofia service day from static GTFS.
// It never loads surface services or planning data into the metro snapshot.
package metrofeed

import (
	"archive/zip"
	"cmp"
	"encoding/csv"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // Minimal runtime images do not contain the Sofia time zone.
)

type Snapshot struct {
	Version string
	Stops   []Stop
	Shapes  []Shape
}

type Stop struct {
	ID, Name, Line, Color, TextColor string
	Lon, Lat                         float64
}

type Shape struct {
	ID, Line string
	Points   [][2]float64 // longitude, latitude, in service direction
}

type feed map[string]*zip.File
type row map[string]string

// Read only the files we need, streaming CSVs without extracting a ZIP to disk.
// Reuse a single row map. Callers must copy any fields they retain.
func (f feed) read(name, columns string, visit func(row) error) error {
	file := f[name]
	if file == nil {
		return fmt.Errorf("missing %s", name)
	}
	const limit = 256 << 20 // Largest table in the audited feed is 60 MiB.
	if file.UncompressedSize64 > limit {
		return fmt.Errorf("%s exceeds %d bytes", name, limit)
	}
	in, err := file.Open()
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	defer func() { _ = in.Close() }()
	r := csv.NewReader(in)
	header, err := r.Read()
	if err != nil {
		return fmt.Errorf("%s header: %w", name, err)
	}
	header[0] = strings.TrimPrefix(header[0], "\uFEFF")
	var indices []int
	fields := strings.Fields(columns)
	selected := fields[:0]
	for _, column := range fields {
		field, optional := strings.CutSuffix(column, "?")
		i := slices.Index(header, field)
		if i < 0 && optional {
			continue
		}
		if i < 0 || slices.Contains(header[i+1:], field) {
			return fmt.Errorf("%s: missing or duplicate %s column", name, field)
		}
		indices = append(indices, i)
		selected = append(selected, field)
	}
	r.ReuseRecord = true
	record := make(row, len(fields))
	for n := 2; ; n++ {
		values, err := r.Read()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		for j, i := range indices {
			record[selected[j]] = values[i]
		}
		if err := visit(record); err != nil {
			return fmt.Errorf("%s record %d: %w", name, n, err)
		}
	}
}

type metadata struct {
	Version     string `json:"version"`
	ServiceDate string `json:"service_date"`
	Start       string `json:"feed_start"`
	End         string `json:"feed_end"`
}

// Parse interprets day in Europe/Sofia. Only complete snapshots may be staged.
func Parse(path string, day time.Time) (*Snapshot, error) {
	var s *Snapshot
	err := readDay(path, day, func(files feed, active map[string]bool, info metadata) error {
		var err error
		s, err = files.metroDay(active, info.Version)
		return err
	})
	return s, err
}

func readDay(path string, day time.Time, visit func(feed, map[string]bool, metadata) error) error {
	loc, err := time.LoadLocation("Europe/Sofia")
	if err != nil {
		return err
	}
	z, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer func() { _ = z.Close() }()
	files := feed{}
	for _, file := range z.File {
		if files[file.Name] != nil {
			return fmt.Errorf("duplicate entry %q", file.Name)
		}
		files[file.Name] = file
	}
	date := day.In(loc)
	s := metadata{ServiceDate: date.Format(time.DateOnly)}
	err = files.read("feed_info.txt", "feed_version feed_start_date feed_end_date", func(r row) error {
		if s.Version != "" || strings.TrimSpace(r["feed_version"]) == "" {
			return fmt.Errorf("expected a single feed version")
		}
		s.Version = r["feed_version"]
		if ok, err := inRange(date, r["feed_start_date"], r["feed_end_date"]); err != nil || !ok {
			return fmt.Errorf("service date %s outside feed validity %s–%s", date.Format(time.DateOnly), r["feed_start_date"], r["feed_end_date"])
		}
		s.Start, s.End = r["feed_start_date"], r["feed_end_date"]
		return nil
	})
	if err != nil {
		return err
	}
	if s.Version == "" {
		return fmt.Errorf("no feed metadata")
	}
	active, err := files.services(date)
	if err != nil {
		return err
	}
	return visit(files, active, s)
}

func (files feed) metroDay(active map[string]bool, version string) (*Snapshot, error) {
	s := &Snapshot{Version: version}
	trips, routes, err := files.trips(active)
	if err != nil {
		return nil, err
	}
	patterns, err := reviewedPatterns(trips)
	if err != nil {
		return nil, err
	}
	if err := files.populate(s, routes, patterns); err != nil {
		return nil, err
	}
	return s, nil
}

const dateLayout = "20060102"

func inRange(date time.Time, start, end string) (bool, error) {
	_, errStart := time.Parse(dateLayout, start)
	_, errEnd := time.Parse(dateLayout, end)
	if errStart != nil || errEnd != nil || start > end {
		return false, fmt.Errorf("invalid date range %s–%s", start, end)
	}
	day := date.Format(dateLayout)
	return start <= day && day <= end, nil
}

func (f feed) services(date time.Time) (map[string]bool, error) {
	active := map[string]bool{}
	if f["calendar.txt"] != nil {
		weekday := strings.ToLower(date.Weekday().String())
		err := f.read("calendar.txt", "service_id start_date end_date "+weekday, func(r row) error {
			in, err := inRange(date, r["start_date"], r["end_date"])
			if err != nil {
				return err
			}
			if in && r[weekday] == "1" {
				active[r["service_id"]] = true
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	if f["calendar_dates.txt"] != nil {
		target := date.Format(dateLayout)
		seen := map[string]bool{}
		err := f.read("calendar_dates.txt", "service_id date exception_type", func(r row) error {
			if r["date"] != target {
				return nil
			}
			id := r["service_id"]
			if seen[id] {
				return fmt.Errorf("duplicate exception for %s on %s", id, target)
			}
			seen[id] = true
			switch r["exception_type"] {
			case "1":
				active[id] = true
			case "2":
				delete(active, id)
			default:
				return fmt.Errorf("invalid exception for %s", id)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	if len(active) == 0 || active[""] {
		return nil, fmt.Errorf("missing valid services on %s", date.Format(time.DateOnly))
	}
	return active, nil
}

type trip struct {
	line, shape string
	stops       []ordered[string]
}

type ordered[T any] struct {
	index int
	value T
}

func sequence(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid sequence %q", s)
	}
	return n, nil
}

func sorted[T any](items []ordered[T]) ([]T, error) {
	slices.SortFunc(items, func(a, b ordered[T]) int { return cmp.Compare(a.index, b.index) })
	values := make([]T, len(items))
	for i, item := range items {
		if i > 0 && item.index == items[i-1].index {
			return nil, fmt.Errorf("duplicate sequence %d", item.index)
		}
		values[i] = item.value
	}
	return values, nil
}

func (f feed) trips(active map[string]bool) (map[string]*trip, map[string]Stop, error) {
	routes := map[string]Stop{}
	err := f.read("routes.txt", "route_id route_type route_color route_text_color", func(r row) error {
		if r["route_type"] != "1" {
			return nil
		}
		line := r["route_id"]
		if routes[line].Line != "" || reviewed[line] == nil {
			return fmt.Errorf("duplicate or unreviewed route %q", line)
		}
		routes[line] = Stop{Line: line, Color: r["route_color"], TextColor: r["route_text_color"]}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	trips := map[string]*trip{}
	err = f.read("trips.txt", "trip_id route_id service_id shape_id", func(r row) error {
		line := r["route_id"]
		if routes[line].Line == "" || !active[r["service_id"]] {
			return nil
		}
		id := r["trip_id"]
		if id == "" || trips[id] != nil || r["shape_id"] == "" {
			return fmt.Errorf("missing trip/shape ID or duplicate trip %q", id)
		}
		trips[id] = &trip{line: line, shape: r["shape_id"]}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	err = f.read("stop_times.txt", "trip_id stop_id stop_sequence", func(r row) error {
		t := trips[r["trip_id"]]
		if t == nil {
			return nil
		}
		n, err := sequence(r["stop_sequence"])
		if err != nil {
			return err
		}
		t.stops = append(t.stops, ordered[string]{n, r["stop_id"]})
		return nil
	})
	return trips, routes, err
}
