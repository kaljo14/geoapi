package metrofeed

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Reviewed 2026-12-24 passenger service. A closure, extension or new branch
// needs a map review before automated refreshes may publish that topology.
// These IDs are validation criteria. Coordinates and names come from GTFS.
var reviewed = map[string][]string{
	"M1": strings.Fields("M1 M2 M3 M4 M5 M6 M7 M8 M9 M10 M11 M12 M13 M14 M15 M16"),
	"M2": strings.Fields("M0 M201 M202 M203 M204 M205 M206 M207 M208 M209 M210 M211 M212"),
	"M3": strings.Fields("M302 M303 M304 M305 M306 M308 M309 M310 M311 M312 M314 M315 M316 M317 M318"),
	"M4": strings.Fields("M1 M2 M3 M4 M5 M6 M7 M8 M9 M10 M11 M12 M13 M18 M19 M20 M21 M22 M23"),
}

type pattern struct {
	line  string
	stops []string
}

// A shape may be used for both full runs and short turns. Require at least
// one full run per direction, then check every short trip against that run.
func reviewedPatterns(trips map[string]*trip) (map[string]pattern, error) {
	sequences := make(map[string][]string, len(trips))
	patterns := map[string]pattern{}
	type direction struct{ line, first string }
	directions := map[direction]string{}
	for id, t := range trips {
		stops, err := sorted(t.stops)
		if err != nil {
			return nil, fmt.Errorf("trip %s: %w", id, err)
		}
		sequences[id] = stops
		want := reviewed[t.line]
		if len(stops) != len(want) {
			continue
		}
		if stops[0] == want[len(want)-1] {
			want = slices.Clone(want)
			slices.Reverse(want)
		}
		if !slices.Equal(stops, want) {
			return nil, fmt.Errorf("%s trip %s has unreviewed stop order", t.line, id)
		}
		d := direction{t.line, stops[0]}
		if existing := directions[d]; existing != "" && existing != t.shape {
			return nil, fmt.Errorf("multiple shapes for %s from %s", d.line, d.first)
		}
		if prev, ok := patterns[t.shape]; ok && (prev.line != t.line || !slices.Equal(prev.stops, stops)) {
			return nil, fmt.Errorf("shape %s reused for different services", t.shape)
		}
		directions[d] = t.shape
		patterns[t.shape] = pattern{t.line, stops}
	}
	if len(directions) != 2*len(reviewed) {
		return nil, fmt.Errorf("expected both directions of every metro line, found %d complete runs", len(directions))
	}
	for id, stops := range sequences {
		t := trips[id]
		p := patterns[t.shape]
		if len(stops) < 2 || p.line != t.line {
			return nil, fmt.Errorf("incomplete or unrecognized trip %s", id)
		}
		at := slices.Index(p.stops, stops[0])
		if at < 0 || at+len(stops) > len(p.stops) || !slices.Equal(p.stops[at:at+len(stops)], stops) {
			return nil, fmt.Errorf("trip %s does not follow shape %s", id, t.shape)
		}
	}
	return patterns, nil
}

func coordinate(lon, lat string) ([2]float64, error) {
	x, ex := strconv.ParseFloat(lon, 64)
	y, ey := strconv.ParseFloat(lat, 64)
	if ex != nil || ey != nil || !(23 < x && x < 23.7 && 42.4 < y && y < 43) {
		return [2]float64{}, fmt.Errorf("invalid Sofia coordinate (%s, %s)", lon, lat)
	}
	return [2]float64{x, y}, nil
}

func (f feed) populate(s *Snapshot, routes map[string]Stop, patterns map[string]pattern) error {
	stops := map[string]Stop{}
	for _, p := range patterns {
		for _, id := range p.stops {
			stops[id] = Stop{}
		}
	}
	err := f.read("stops.txt", "stop_id stop_name stop_lon stop_lat", func(r row) error {
		id := r["stop_id"]
		stop, ok := stops[id]
		if !ok {
			return nil
		}
		name := strings.TrimSpace(r["stop_name"])
		if name == "" || stop.ID != "" {
			return fmt.Errorf("duplicate or unnamed stop %s", id)
		}
		point, err := coordinate(r["stop_lon"], r["stop_lat"])
		if err != nil {
			return err
		}
		stops[id] = Stop{ID: id, Name: name, Lon: point[0], Lat: point[1]}
		return nil
	})
	if err != nil {
		return err
	}
	for _, line := range slices.Sorted(maps.Keys(routes)) {
		route := routes[line]
		for _, id := range reviewed[line] {
			stop := stops[id]
			if stop.ID == "" {
				return fmt.Errorf("missing stop %s on %s", id, line)
			}
			stop.Line, stop.Color, stop.TextColor = line, route.Color, route.TextColor
			s.Stops = append(s.Stops, stop)
		}
	}

	paths := map[string][]ordered[[2]float64]{}
	err = f.read("shapes.txt", "shape_id shape_pt_lon shape_pt_lat shape_pt_sequence", func(r row) error {
		id := r["shape_id"]
		if _, ok := patterns[id]; !ok {
			return nil
		}
		n, err := sequence(r["shape_pt_sequence"])
		if err != nil {
			return err
		}
		point, err := coordinate(r["shape_pt_lon"], r["shape_pt_lat"])
		if err != nil {
			return err
		}
		paths[id] = append(paths[id], ordered[[2]float64]{n, point})
		return nil
	})
	if err != nil {
		return err
	}
	for _, id := range slices.Sorted(maps.Keys(patterns)) {
		p := patterns[id]
		points, err := sorted(paths[id])
		if err != nil {
			return fmt.Errorf("shape %s: %w", id, err)
		}
		if err := p.validate(points, stops); err != nil {
			return fmt.Errorf("shape %s: %w", id, err)
		}
		s.Shapes = append(s.Shapes, Shape{ID: id, Line: p.line, Points: points})
	}
	return nil
}

// Local metre approximation sufficient for sanity checks within Sofia.
func metres(a, b [2]float64) float64 {
	return math.Hypot((a[0]-b[0])*82000, (a[1]-b[1])*111000)
}

func nearest(points [][2]float64, stop Stop) (int, float64) {
	at, best := -1, math.Inf(1)
	for i, point := range points {
		if d := metres(point, [2]float64{stop.Lon, stop.Lat}); d < best {
			at, best = i, d
		}
	}
	return at, best
}

func (p pattern) validate(points [][2]float64, stops map[string]Stop) error {
	if len(points) < len(p.stops) {
		return fmt.Errorf("missing or truncated geometry")
	}
	for i := 1; i < len(points); i++ {
		if metres(points[i-1], points[i]) > 2500 {
			return fmt.Errorf("geometry jumps over 2.5 km")
		}
	}
	last := -1
	for i, id := range p.stops {
		stop := stops[id]
		at, d := nearest(points, stop)
		// In the reference feed all stops have a vertex within 18 m.
		if d > 100 || at <= last {
			return fmt.Errorf("does not reach stop %s in order", id)
		}
		// Terminal tracks can extend past the platform (442 m at Vitosha).
		point := [2]float64{stop.Lon, stop.Lat}
		if (i == 0 && metres(point, points[0]) > 600) ||
			(i == len(p.stops)-1 && metres(point, points[len(points)-1]) > 600) {
			return fmt.Errorf("unexpected track beyond terminus %s", id)
		}
		last = at
	}
	return nil
}

type Segment struct {
	Shared bool
	Points [][2]float64
}

// Segments returns tile geometry. Orient both shared tracks from Slivnitsa
// to Mladost I so that line offsets always fall on the same side of the track.
// The original shape retains GTFS direction for service and audit purposes.
func (s Shape) Segments(stops []Stop) []Segment {
	if s.Line != "M1" && s.Line != "M4" {
		return []Segment{{Points: s.Points}}
	}
	start, split := -1, -1
	for _, stop := range stops {
		if stop.Line != s.Line {
			continue
		}
		switch stop.ID {
		case "M1":
			start, _ = nearest(s.Points, stop)
		case "M13":
			split, _ = nearest(s.Points, stop)
		}
	}
	if start < 0 || split <= 0 || split >= len(s.Points)-1 || split == start {
		return nil
	}
	points := s.Points
	if start > split {
		points = slices.Clone(points)
		slices.Reverse(points)
		split = len(points) - 1 - split
	}
	return []Segment{{Shared: true, Points: points[:split+1]}, {Points: points[split:]}}
}
