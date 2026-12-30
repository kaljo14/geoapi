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
		"stop_times.txt":     "trip_id,stop_id,stop_sequence,departure_time,pickup_type\nt1,b,2,08:59:59,\nt1,a,1,8:55:00,0\nt1,c,3,09:04:00,\nt2,a,1,08:00:00,\nt2,b,2,08:01:00,1\nt2,c,3,08:02:00,\nt3,b,1,25:10:00,0\nt3,c,2,25:15:00,\n",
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
	require.Equal(t, 26, s.ServiceHours)
	require.Len(t, s.Pickups, 4)
	require.Equal(t, 2, s.Stops["a"].Departures["A"][8])
	require.Equal(t, 1, s.Stops["b"].Departures["A"][8])
	require.Equal(t, 1, s.Stops["b"].Departures["A"][25])
	require.Zero(t, s.Stops["b"].Departures["A"][1])
	require.Empty(t, s.Stops["c"].Departures)
	oldTimes := files["stop_times.txt"]
	files["stop_times.txt"] = "trip_id,stop_id,stop_sequence,departure_time\n" +
		"t1,a,1,09:10:00\nt1,b,2,09:15:00\nt2,a,1,09:15:00\nt2,b,2,09:20:00\n" +
		"t3,b,1,09:25:00\nt3,c,2,09:30:00\n"
	optional, err := ParseSurface(archive(t, files), auditDate)
	require.NoError(t, err)
	require.Equal(t, 24, optional.ServiceHours)
	require.Equal(t, 2, optional.Stops["a"].Departures["A"][9])
	files["stop_times.txt"] = oldTimes
	for _, tc := range []struct{ file, from, to string }{
		{"stop_times.txt", "t1,b,2", "t1,b,1"},
		{"stop_times.txt", "t3,b,1", "t3,unknown,1"},
		{"stop_times.txt", "25:10:00", "48:00:00"},
		{"stop_times.txt", "25:10:00", "08:60:00"},
		{"stop_times.txt", "25:10:00", "08:00:60"},
		{"stop_times.txt", "25:10:00", ""},
		{"stop_times.txt", "25:10:00,0", "25:10:00,4"},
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
	files["stop_times.txt"] = strings.Replace(files["stop_times.txt"], "t3,c,2,25:15:00,",
		"t3,c,2,25:15:00,2\nt3,b,3,25:17:00,\nt3,a,4,25:18:00,3\nt3,b,5,26:00:00,\nt3,c,6,26:05:00,", 1)
	s, err = ParseSurface(archive(t, files), auditDate)
	require.NoError(t, err)
	require.Len(t, s.Pickups, 5)
	require.Equal(t, 1, s.Stops["b"].Departures["A"][25])
	require.Equal(t, 1, s.Stops["b"].Departures["A"][26])
	require.Empty(t, s.Stops["c"].Departures)
	files["frequencies.txt"] = "trip_id,start_time,end_time,headway_secs\n"
	_, err = ParseSurface(archive(t, files), auditDate)
	require.ErrorContains(t, err, "frequency-based")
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
	require.Equal(t, 29, s.ServiceHours)
	require.Len(t, s.Pickups, 223133)
	require.Equal(t, 4, s.Stops["TM1308"].Departures["TM34"][8])
	require.Equal(t, 4, s.Stops["TM1308"].Departures["TM55"][8])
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
