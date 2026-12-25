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

func TestSearchTransit(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/metro/stops":
			_, _ = io.WriteString(w, `{"features":[
				{"geometry":{"type":"Point","coordinates":[23.3,42.704]},"properties":{"stop_id":"B","line":"M3"}},
				{"geometry":{"type":"Point","coordinates":[23.3,42.701]},"properties":{"stop_id":"A","line":"M4"}},
				{"geometry":{"type":"Point","coordinates":[23.3,42.701]},"properties":{"stop_id":"A","line":"M1"}},
				{"geometry":{"type":"Point","coordinates":[23.3,42.705]},"properties":{"stop_id":"C","line":"M2"}}
			]}`)
		case "/api/metro/transit-stops":
			_, _ = io.WriteString(w, `{"features":[
				{"geometry":{"type":"Point","coordinates":[23.3,42.7]},"properties":{"stop_id":"A","stop_type":"other"}},
				{"geometry":{"type":"Point","coordinates":[23.3,42.701]},"properties":{"stop_id":"T","stop_type":"tram"}}
			]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	handle := transitHandler(NewClient(api.URL))
	fetch := func(mode string) map[string]any {
		var req mcp.CallToolRequest
		req.Params.Arguments = map[string]any{"lat": 42.7, "lng": 23.3, "mode": mode, "limit": 1}
		result, err := handle(t.Context(), req)
		require.NoError(t, err)
		require.False(t, result.IsError)
		var data map[string]any
		require.NoError(t, json.Unmarshal([]byte(result.Content[0].(mcp.TextContent).Text), &data))
		return data
	}
	metro := fetch("metro")
	require.EqualValues(t, 4, metro["source_records"])
	require.EqualValues(t, 3, metro["usable_stop_ids"])
	require.EqualValues(t, 2, metro["total"])
	require.Len(t, metro["stops"], 1)
	first := metro["stops"].([]any)[0].(map[string]any)
	require.Equal(t, "A", first["stop_id"])
	require.EqualValues(t, 111, first["distance_meters"])
	require.Equal(t, []any{"M1", "M4"}, first["lines"])
	surface := fetch("surface")
	require.EqualValues(t, 1, surface["total"])
	require.Equal(t, "T", surface["stops"].([]any)[0].(map[string]any)["stop_id"])
}
