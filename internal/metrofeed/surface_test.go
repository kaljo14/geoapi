package metrofeed

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSurfaceCalendar(t *testing.T) {
	files := map[string]string{
		"feed_info.txt":      "feed_version,feed_start_date,feed_end_date\n1,20261224,20261226\n",
		"calendar.txt":       "service_id,start_date,end_date,thursday\nregular,20261224,20261226,1\n",
		"calendar_dates.txt": "service_id,date,exception_type\nextra,20261224,1\nregular,20261224,2\n",
		"routes.txt":         "route_id,route_type,route_short_name\nA,3,7\nM,1,M1\n",
		"trips.txt":          "trip_id,route_id,service_id,shape_id\nt1,A,extra,s\nt2,A,extra,s\nt3,A,extra,s\nt4,A,regular,missing\nt5,M,extra,metro\n",
		"stop_times.txt":     "trip_id,stop_id,stop_sequence\nt1,b,2\nt1,a,1\nt1,c,3\nt2,a,1\nt2,b,2\nt2,c,3\nt3,b,1\nt3,c,2\n",
		"stops.txt":          "stop_id,stop_code,stop_name,stop_lon,stop_lat,location_type\na,01,А,23.30,42.68,0\nb,02,Б,23.31,42.68,0\nc,03,В,23.32,42.68,0\n",
		"translations.txt":   "table_name,field_name,language,field_value,translation\nstops,stop_name,en,Б,B\n",
		"shapes.txt":         "shape_id,shape_pt_lon,shape_pt_lat,shape_pt_sequence\ns,23.32,42.68,3\ns,23.31,42.68,2\ns,23.30,42.68,1\n",
	}
	s, err := ParseSurface(archive(t, files), auditDate)
	require.NoError(t, err)
	require.Equal(t, "2026-12-24", s.ServiceDate)
	require.Equal(t, "B", s.Stops["b"].English)
	require.Len(t, s.Patterns, 2)
	require.Equal(t, 2, s.Patterns[0].Trips)
	require.Equal(t, []string{"a", "b", "c"}, s.Patterns[0].Stops)
	require.Equal(t, []string{"b", "c"}, s.Patterns[1].Stops)
	for _, tc := range []struct{ file, from, to string }{
		{"stop_times.txt", "t1,b,2", "t1,b,1"},
		{"stop_times.txt", "t3,b,1", "t3,unknown,1"},
		{"stops.txt", "23.30", "NaN"},
		{"stops.txt", "23.30", "23.43"},
		{"trips.txt", "t3,A,extra,s", "t3,A,extra,missing"},
		{"feed_info.txt", "20261224", "20261226"},
	} {
		old := files[tc.file]
		files[tc.file] = strings.Replace(old, tc.from, tc.to, 1)
		_, err := ParseSurface(archive(t, files), auditDate)
		require.Error(t, err, tc.file)
		files[tc.file] = old
	}
}

func TestDecemberSurface(t *testing.T) {
	path := os.Getenv("SOFIA_GTFS_ZIP")
	if path == "" {
		t.Skip("set SOFIA_GTFS_ZIP for the full December 24th replay")
	}
	s, err := ParseSurface(path, auditDate)
	require.NoError(t, err)
	require.Len(t, s.Shapes, 421)
	require.Len(t, s.Patterns, 426)
	require.Len(t, s.Stops, 3148)
	routes := map[string]string{}
	trips := 0
	for _, p := range s.Patterns {
		routes[p.Route] = p.Mode
		trips += p.Trips
	}
	require.Equal(t, 9416, trips)
	modes := map[string]int{}
	for _, mode := range routes {
		modes[mode]++
	}
	require.Equal(t, map[string]int{"bus": 87, "tram": 17, "trolleybus": 17}, modes)
	for id, st := range s.Stops {
		require.NotEmpty(t, st.English, id)
	}
	require.Nil(t, s.Stops["A1074"])
	require.Nil(t, s.Stops["TM6181"])
	require.NotEmpty(t, s.Stops["TM1074"].Transfers)
}
