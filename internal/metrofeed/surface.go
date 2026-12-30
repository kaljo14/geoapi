package metrofeed

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// SurfaceDay only includes trips that run on ServiceDate. Stop order, including
// short turns and repeated stops on circular routes, comes from stop_times.
// Sofia leaves direction_id blank. The ordered stops identify the destination.
type SurfaceDay struct {
	metadata
	ServiceHours int                     `json:"service_hours"`
	Pickups      []SurfacePickup         `json:"-"`
	Stops        map[string]*SurfaceStop `json:"stops"`
	Shapes       map[string][][2]float64 `json:"shapes"`
	Patterns     []SurfacePattern        `json:"patterns"`
}

// Trip is a snapshot-local index assigned in sorted GTFS trip_id order.
// Only the database needs trip identity across platforms.
type SurfacePickup struct {
	Stop, Route string
	Hour, Trip  int
}
type SurfaceStop struct {
	Mode       string           `json:"mode"`
	Code       string           `json:"code"`
	Name       string           `json:"name"`
	English    string           `json:"en,omitempty"`
	Point      [2]float64       `json:"point"`
	Transfers  []transfer       `json:"transfers,omitempty"`
	Departures map[string][]int `json:"departures"`
}
type transfer struct {
	To      string `json:"to"`
	Seconds int    `json:"seconds"`
}
type SurfacePattern struct {
	Route  string   `json:"route"`
	Number string   `json:"number"`
	Mode   string   `json:"mode"`
	Shape  string   `json:"shape"`
	Stops  []string `json:"stops"`
	Trips  int      `json:"trips"`
}

func ParseSurface(path string, day time.Time) (*SurfaceDay, error) {
	var s *SurfaceDay
	err := readDay(path, day, func(f feed, active map[string]bool, info metadata) error {
		if f["frequencies.txt"] != nil {
			return fmt.Errorf("frequency-based surface trips need expansion")
		}
		s = &SurfaceDay{metadata: info, ServiceHours: 24, Stops: map[string]*SurfaceStop{}, Shapes: map[string][][2]float64{}}
		if err := f.patterns(s, active); err != nil {
			return err
		}
		if err := f.platforms(s); err != nil {
			return err
		}
		return f.paths(s)
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (f feed) patterns(s *SurfaceDay, active map[string]bool) error {
	modes := map[string]string{"0": "tram", "3": "bus", "11": "trolleybus"}
	routes := map[string]SurfacePattern{}
	err := f.read("routes.txt", "route_id route_type route_short_name", func(r row) error {
		mode := modes[r["route_type"]]
		if mode == "" {
			return nil
		}
		id, number := r["route_id"], strings.TrimSpace(r["route_short_name"])
		if id == "" || number == "" || routes[id].Route != "" {
			return fmt.Errorf("duplicate or unnamed route %q", id)
		}
		routes[id] = SurfacePattern{Route: id, Number: number, Mode: mode}
		return nil
	})
	if err != nil {
		return err
	}
	type call struct {
		stop, departure, pickup string
	}
	type surfaceTrip struct {
		line, shape string
		calls       []ordered[call]
	}
	trips := map[string]*surfaceTrip{}
	err = f.read("trips.txt", "trip_id route_id service_id shape_id", func(r row) error {
		route := r["route_id"]
		if routes[route].Route == "" || !active[r["service_id"]] {
			return nil
		}
		id := r["trip_id"]
		if id == "" || trips[id] != nil || r["shape_id"] == "" {
			return fmt.Errorf("incomplete or duplicate surface trip %q", id)
		}
		trips[id] = &surfaceTrip{line: route, shape: r["shape_id"]}
		return nil
	})
	if err != nil {
		return err
	}
	err = f.read("stop_times.txt", "trip_id stop_id stop_sequence departure_time pickup_type?", func(r row) error {
		t := trips[r["trip_id"]]
		if t == nil {
			return nil
		}
		n, err := sequence(r["stop_sequence"])
		if err != nil {
			return err
		}
		t.calls = append(t.calls, ordered[call]{n, call{r["stop_id"], r["departure_time"], r["pickup_type"]}})
		return nil
	})
	if err != nil {
		return err
	}
	// Some shapes are shared between routes. Group only exact matches.
	type key struct{ route, shape string }
	idx := map[key][]int{}
	for tripIndex, id := range slices.Sorted(maps.Keys(trips)) {
		t := trips[id]
		calls, err := sorted(t.calls)
		if err != nil || len(calls) < 2 {
			return fmt.Errorf("invalid stops on trip %s", id)
		}
		stops := make([]string, len(calls))
		// A repeated platform counts once per hour for this trip. Even if
		// pickup_type is blank, the final call offers no onward service.
		seen := map[SurfacePickup]bool{}
		for i, c := range calls {
			stops[i] = c.stop
			switch c.pickup {
			case "1", "2", "3":
				continue
			case "", "0":
			default:
				return fmt.Errorf("invalid pickup_type on trip %s", id)
			}
			if i == len(calls)-1 {
				continue
			}
			hour, err := serviceHour(c.departure)
			if err != nil {
				return fmt.Errorf("trip %s platform %s: %w", id, c.stop, err)
			}
			s.ServiceHours = max(s.ServiceHours, hour+1)
			pickup := SurfacePickup{Stop: c.stop, Route: t.line, Trip: tripIndex, Hour: hour}
			if !seen[pickup] {
				seen[pickup] = true
				s.Pickups = append(s.Pickups, pickup)
			}
		}
		k := key{t.line, t.shape}
		existing := slices.IndexFunc(idx[k], func(i int) bool { return slices.Equal(s.Patterns[i].Stops, stops) })
		if existing >= 0 {
			s.Patterns[idx[k][existing]].Trips++
			continue
		}
		p := routes[t.line]
		p.Shape, p.Stops, p.Trips = t.shape, stops, 1
		for _, stop := range stops {
			if stop == "" || s.Stops[stop] != nil && s.Stops[stop].Mode != p.Mode {
				return fmt.Errorf("invalid or mixed platform %q", stop)
			}
			s.Stops[stop] = &SurfaceStop{Mode: p.Mode, Departures: map[string][]int{}}
		}
		s.Shapes[p.Shape] = nil
		idx[k] = append(idx[k], len(s.Patterns))
		s.Patterns = append(s.Patterns, p)
	}
	if len(s.Patterns) == 0 {
		return fmt.Errorf("no scheduled surface trips")
	}
	for _, p := range s.Pickups {
		byRoute := s.Stops[p.Stop].Departures
		if byRoute[p.Route] == nil {
			byRoute[p.Route] = make([]int, s.ServiceHours)
		}
		byRoute[p.Route][p.Hour]++
	}
	return nil
}

// Bound the supported service day without folding 24:xx into 00:xx.
func serviceHour(value string) (int, error) {
	parts := strings.Split(value, ":")
	if len(parts) != 3 || len(parts[0]) < 1 || len(parts[0]) > 2 || len(parts[1]) != 2 || len(parts[2]) != 2 {
		return 0, fmt.Errorf("invalid departure_time %q", value)
	}
	var hour int
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 8)
		if err != nil || n >= 60 || i == 0 && n >= 48 {
			return 0, fmt.Errorf("invalid departure_time %q", value)
		}
		if i == 0 {
			hour = int(n)
		}
	}
	return hour, nil
}

func (f feed) platforms(s *SurfaceDay) error {
	en := map[string]string{}
	if f["translations.txt"] != nil {
		err := f.read("translations.txt", "table_name field_name language field_value translation", func(r row) error {
			if r["table_name"] == "stops" && r["field_name"] == "stop_name" && r["language"] == "en" {
				en[strings.TrimSpace(r["field_value"])] = strings.TrimSpace(r["translation"])
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	err := f.read("stops.txt", "stop_id stop_code stop_name stop_lon stop_lat location_type", func(r row) error {
		st := s.Stops[r["stop_id"]]
		if st == nil {
			return nil
		}
		name := strings.TrimSpace(r["stop_name"])
		if name == "" || st.Name != "" || r["location_type"] != "" && r["location_type"] != "0" {
			return fmt.Errorf("invalid or duplicate platform %s", r["stop_id"])
		}
		p, err := coordinate(r["stop_lon"], r["stop_lat"])
		if err != nil {
			return err
		}
		st.Point, st.Code, st.Name, st.English = p, r["stop_code"], name, en[name]
		return nil
	})
	if err != nil {
		return err
	}
	for id, st := range s.Stops {
		if st.Name == "" {
			return fmt.Errorf("missing platform %s", id)
		}
	}
	if f["transfers.txt"] == nil {
		return nil
	}
	// Only platform-wide, directional transfers with an explicit minimum.
	// Keep the shortest four scheduled surface connections at each stop.
	err = f.read("transfers.txt", "from_stop_id to_stop_id from_route_id to_route_id from_trip_id to_trip_id transfer_type min_transfer_time", func(r row) error {
		id, to := r["from_stop_id"], r["to_stop_id"]
		if id == to || s.Stops[id] == nil || s.Stops[to] == nil || r["transfer_type"] != "2" ||
			r["from_route_id"] != "" || r["to_route_id"] != "" || r["from_trip_id"] != "" || r["to_trip_id"] != "" {
			return nil
		}
		seconds, err := strconv.Atoi(r["min_transfer_time"])
		if err != nil || seconds < 0 {
			return fmt.Errorf("invalid transfer time")
		}
		s.Stops[id].Transfers = append(s.Stops[id].Transfers, transfer{To: to, Seconds: seconds})
		return nil
	})
	if err != nil {
		return err
	}
	for _, st := range s.Stops {
		slices.SortFunc(st.Transfers, func(a, b transfer) int { return cmp.Or(cmp.Compare(a.Seconds, b.Seconds), cmp.Compare(a.To, b.To)) })
		st.Transfers = slices.Clone(st.Transfers[:min(len(st.Transfers), 4)])
	}
	return nil
}

func (f feed) paths(s *SurfaceDay) error {
	paths := map[string][]ordered[[2]float64]{}
	err := f.read("shapes.txt", "shape_id shape_pt_lon shape_pt_lat shape_pt_sequence", func(r row) error {
		id := r["shape_id"]
		if _, ok := s.Shapes[id]; !ok {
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
		for i := range point {
			point[i] = math.Round(point[i]*1e5) / 1e5
		}
		paths[id] = append(paths[id], ordered[[2]float64]{n, point})
		return nil
	})
	if err != nil {
		return err
	}
	for id := range s.Shapes {
		points, err := sorted(paths[id])
		points = slices.Compact(points)
		if err != nil || len(points) < 2 {
			return fmt.Errorf("invalid or missing shape %s", id)
		}
		for i := 1; i < len(points); i++ {
			if metres(points[i-1], points[i]) > 3000 {
				return fmt.Errorf("geometry jumps over 3 km on shape %s", id)
			}
		}
		s.Shapes[id] = points
	}
	for _, p := range s.Patterns {
		points := s.Shapes[p.Shape]
		for _, id := range p.Stops {
			pt := s.Stops[id].Point
			_, d := nearest(points, Stop{Lon: pt[0], Lat: pt[1]})
			if d > 300 {
				return fmt.Errorf("disconnected shape %s and platform %s (%.0f m)", p.Shape, id, d)
			}
		}
	}
	return nil
}
