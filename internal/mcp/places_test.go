package mcp

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"
)

func TestSearchPlacesCoverageAndPagination(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.RequestURI() != "/api/places?category=grocery+store&tag=big-chains" {
			t.Errorf("unexpected upstream request %s %s", r.Method, r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `[
			{"name":"Further","business_status":"OPERATIONAL","lat":42.704,"lng":23.3},
			{"name":"Nearest","business_status":"OPERATIONAL","lat":42.7,"lng":23.3,"scraped_at":"2025-11-18T21:32:02Z","reviews":"untrusted"},
			{"name":"Outside","business_status":"OPERATIONAL","lat":42.705,"lng":23.3,"scraped_at":"2026-04-03T10:48:08Z"},
			{"name":"Closed","business_status":"CLOSED_TEMPORARILY","lat":42.7,"lng":23.3,"scraped_at":"2026-05-01T10:00:00Z"},
			{"name":"No coordinates","business_status":"OPERATIONAL","lat":0,"lng":0,"scraped_at":"2026-06-01T10:00:00Z"}
		]`)
	}))
	defer api.Close()
	handle := searchPlacesHandler(NewClient(api.URL))
	fetch := func(args map[string]any) map[string]any {
		var req mcp.CallToolRequest
		req.Params.Arguments = args
		out, err := handle(t.Context(), req)
		require.NoError(t, err)
		require.False(t, out.IsError, "%v", out.Content)
		var data map[string]any
		require.NoError(t, json.Unmarshal([]byte(out.Content[0].(mcp.TextContent).Text), &data))
		return data
	}
	args := map[string]any{"category": "grocery store", "tag": "big-chains", "lat": 42.7, "lng": 23.3, "limit": 1}
	page := fetch(args)
	require.Equal(t, "ready", page["status"])
	require.EqualValues(t, 5, page["source_records"])
	require.EqualValues(t, 3, page["usable_records"])
	require.Equal(t, "2026-04-03T10:48:08Z", page["latest_scraped_at"])
	require.EqualValues(t, 2, page["total"])
	require.EqualValues(t, 1, page["next_offset"])
	require.Len(t, page["places"], 1)
	first := page["places"].([]any)[0].(map[string]any)
	require.Equal(t, "Nearest", first["name"])
	require.EqualValues(t, 0, first["distance_meters"])
	require.NotContains(t, first, "reviews")

	args["offset"] = page["next_offset"]
	second := fetch(args)
	require.Nil(t, second["next_offset"])
	require.EqualValues(t, 445, second["places"].([]any)[0].(map[string]any)["distance_meters"])

	args["lat"], args["offset"] = 42.71, 0
	require.EqualValues(t, 0, fetch(args)["total"])
	delete(args, "lat")
	delete(args, "lng")
	require.EqualValues(t, 3, fetch(args)["total"])
}

func TestSearchPlacesNoData(t *testing.T) {
	q := placeSearch{Limit: 10}
	for _, rows := range [][]placeRecord{nil, {{Lat: 42, Lng: 0, Status: "OPERATIONAL"}}} {
		got := q.page(rows)
		require.Equal(t, "no_data", got["status"])
		require.Nil(t, got["total"])
		require.Empty(t, got["places"])
	}
}

func TestSearchPlacesRejectsInvalidFilters(t *testing.T) {
	handle := searchPlacesHandler(nil)
	for _, args := range []map[string]any{
		{"lat": 42.7}, {"radius_meters": 500}, {"lat": 91, "lng": 23},
		{"lat": 42, "lng": 23, "radius_meters": 0}, {"offset": -1},
		{"limit": 26}, {"limit": 1.5}, {"tag": "%"},
	} {
		var req mcp.CallToolRequest
		req.Params.Arguments = args
		out, err := handle(t.Context(), req)
		require.NoError(t, err)
		require.True(t, out.IsError, "%v", args)
	}
}
