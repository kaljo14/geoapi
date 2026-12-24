package metrofeed

import (
	"archive/zip"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

var auditDate = time.Date(2026, 12, 23, 22, 15, 0, 0, time.UTC) // 24 December in Sofia

// Reproduce the live audit offline with the December feed, without making
// network requests during CI or committing the full city ZIP to the repository.
func TestDecemberFeed(t *testing.T) {
	s, err := Parse("../../testdata/metro/sofia-20261224.zip", auditDate)
	if err != nil {
		t.Fatal(err)
	}
	if original := os.Getenv("SOFIA_GTFS_ZIP"); original != "" {
		full, err := Parse(original, auditDate)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(full, s) {
			t.Fatal("reduced fixture differs from full service-day snapshot")
		}
	}
	checkSnapshot(t, s)
	if s.Version != "1.2" {
		t.Fatalf("unexpected version %s", s.Version)
	}
	for _, sh := range s.Shapes {
		if sh.ID != sh.Line+"_0" && sh.ID != sh.Line+"_1" {
			t.Errorf("unexpected shape %s", sh.ID)
		}
	}
}

func checkSnapshot(t *testing.T, s *Snapshot) {
	t.Helper()
	stops := map[string]Stop{}
	count := map[string]int{}
	for _, stop := range s.Stops {
		stops[stop.ID] = stop
		count[stop.Line]++
	}
	if len(s.Stops) != 63 || len(stops) != 50 || len(s.Shapes) != 8 {
		t.Fatalf("got %d memberships, %d stops, %d shapes", len(s.Stops), len(stops), len(s.Shapes))
	}
	for line, n := range map[string]int{"M1": 16, "M2": 13, "M3": 15, "M4": 19} {
		if count[line] != n {
			t.Errorf("%s has %d stops", line, count[line])
		}
	}
	for _, id := range []string{"M302", "M303", "M304"} {
		if stops[id].Line != "M3" {
			t.Errorf("M3 missing %s", id)
		}
	}
	endpoints := map[string][2]string{"M1": {"M1", "M16"}, "M2": {"M0", "M212"}, "M3": {"M302", "M318"}, "M4": {"M1", "M23"}}
	dirs := map[string]bool{}
	total := 0
	for _, sh := range s.Shapes {
		a, b := nearest(sh.Points, stops[endpoints[sh.Line][0]])
		c, d := nearest(sh.Points, stops[endpoints[sh.Line][1]])
		if b > 100 || d > 100 {
			t.Errorf("missing endpoint %s", sh.ID)
		}
		dirs[fmt.Sprint(sh.Line, a < c)] = true
		before := slices.Clone(sh.Points)
		segments := sh.Segments(s.Stops)
		total += len(segments)
		if sh.Line == "M1" || sh.Line == "M4" {
			if len(segments) != 2 || !segments[0].Shared || segments[1].Shared {
				t.Fatalf("bad split on %s", sh.ID)
			}
			shared := segments[0].Points
			a, _ := nearest(shared, stops["M1"])
			b, _ := nearest(shared, stops["M13"])
			if a >= b || b != len(shared)-1 || shared[b] != segments[1].Points[0] {
				t.Errorf("bad shared orientation or discontinuity on %s", sh.ID)
			}
		} else if len(segments) != 1 || segments[0].Shared {
			t.Errorf("unexpected shared track on %s", sh.ID)
		}
		if !slices.Equal(sh.Points, before) {
			t.Errorf("mutated shape %s", sh.ID)
		}
	}
	if len(dirs) != 8 || total != 12 {
		t.Errorf("got %d directions, %d tile segments", len(dirs), total)
	}
}

// A small complete network with synthetic coordinates and shuffled input.
// Include inactive and surface trips plus a stale combined shape with no stops.
func fixture() map[string]string {
	f := map[string]string{
		"feed_info.txt":      "feed_version,feed_start_date,feed_end_date\nfixture,20261224,20261225\n",
		"calendar_dates.txt": "service_id,date,exception_type\nextra,20261224,1\nclosed,20261224,2\n",
		"calendar.txt":       "service_id,start_date,end_date,thursday\nregular,20261224,20261224,1\nclosed,20261221,20261225,1\nother,20261221,20261225,0\n",
		"routes.txt":         "\uFEFFroute_id,route_type,route_color,route_text_color\nbus,3,111111,FFFFFF\n",
		"trips.txt":          "route_id,trip_id,service_id,shape_id\nbus,ignored,extra,surface\nM1,closed,closed,M1M2_0\nM2,other,other,M1M2_1\n",
		"stop_times.txt":     "trip_id,stop_sequence,stop_id\n",
		"stops.txt":          "stop_id,stop_name,stop_lat,stop_lon\n",
		"shapes.txt":         "shape_id,shape_pt_sequence,shape_pt_lat,shape_pt_lon\nM1M2_0,1,42.71,23.38\n",
	}
	coords := map[string]string{}
	for _, line := range []string{"M1", "M2", "M3", "M4"} {
		f["routes.txt"] += line + ",1,00FF00,FFFFFF\n"
		for i, id := range reviewed[line] {
			if coords[id] == "" {
				coords[id] = fmt.Sprintf("42.7000,%.4f", 23.2+float64(i)*.01)
				f["stops.txt"] += id + ",station " + id + "," + coords[id] + "\n"
			}
		}
		for d, service := range []string{"regular", "extra"} {
			shape := fmt.Sprintf("%s_%d", line, d)
			f["trips.txt"] += fmt.Sprintf("%s,t%s,%s,%s\n", line, shape, service, shape)
			stops := slices.Clone(reviewed[line])
			if d == 0 {
				slices.Reverse(stops)
			}
			for i, id := range stops {
				n := len(stops) - i
				f["stop_times.txt"] += fmt.Sprintf("t%s,%d,%s\n", shape, n, id)
				f["shapes.txt"] += fmt.Sprintf("%s,%d,%s\n", shape, n, coords[id])
			}
		}
	}
	f["trips.txt"] += "M3,short,extra,M3_0\n"
	f["stop_times.txt"] += "short,2,M304\nshort,1,M303\n"
	return f
}

func archive(t *testing.T, f map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "static.zip")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(file)
	for name, data := range f {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestParse(t *testing.T) {
	for _, mode := range []string{"calendar plus exceptions", "exceptions only", "calendar only"} {
		t.Run(mode, func(t *testing.T) {
			f := fixture()
			switch mode {
			case "exceptions only":
				delete(f, "calendar.txt")
				f["calendar_dates.txt"] += "regular,20261224,1\n"
			case "calendar only":
				delete(f, "calendar_dates.txt")
				f["calendar.txt"] = "service_id,start_date,end_date,thursday\nextra,20261224,20261225,1\nregular,20261224,20261225,1\n"
			}
			s, err := Parse(archive(t, f), auditDate)
			if err != nil {
				t.Fatal(err)
			}
			checkSnapshot(t, s)
			if s.Version != "fixture" || s.Stops[0].Color != "00FF00" || s.Stops[0].TextColor != "FFFFFF" || s.Stops[0].Lon != 23.2 || s.Stops[0].Lat != 42.7 {
				t.Fatal("lost feed metadata, color or coordinate order")
			}
		})
	}
}

func TestRejectInvalid(t *testing.T) {
	for _, tc := range []struct{ name, file, from, to string }{
		{"expired", "feed_info.txt", "20261224,20261225", "20261220,20261223"},
		{"premature", "feed_info.txt", "20261224,20261225", "20261225,20261226"},
		{"missing sequence", "shapes.txt", "shape_pt_sequence", "bad"},
		{"missing active shape", "shapes.txt", "M1_0,", "wrong,"},
		{"invalid coordinate", "shapes.txt", "42.7000", "NaN"},
		{"duplicate point", "shapes.txt", "M3_0,1,", "M3_0,2,"},
		{"missing station", "stops.txt", "M303,station", "other,station"},
		{"wrong stop order", "stop_times.txt", "tM1_0,1,M1\n", "tM1_0,1,M16\n"},
		{"extra stop", "stop_times.txt", "short,2,M304", "short,2,M999"},
		{"missing direction", "trips.txt", "M1,tM1_0,regular", "M1,tM1_0,inactive"},
		{"scheduled combined shape", "trips.txt", "M1,tM1_0,regular,M1_0", "M1,tM1_0,regular,M1M2_0"},
		{"route type changed", "routes.txt", "M3,1,", "M3,0,"},
		{"invalid exception", "calendar_dates.txt", "20261224,1", "20261224,3"},
		{"bad geometry", "stops.txt", "M1,station M1,42.7000", "M1,station M1,42.9000"},
		{"invalid short turn", "stop_times.txt", "short,2,M304", "short,2,M316"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := fixture()
			if !strings.Contains(f[tc.file], tc.from) {
				t.Fatal("fixture changed")
			}
			f[tc.file] = strings.ReplaceAll(f[tc.file], tc.from, tc.to)
			if s, err := Parse(archive(t, f), auditDate); s != nil || err == nil {
				t.Fatal("accepted invalid feed")
			}
		})
	}
}
