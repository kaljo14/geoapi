package mcp

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/stretchr/testify/require"
)

func testTools(t *testing.T, api http.HandlerFunc) *server.MCPServer {
	t.Helper()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	s := server.NewMCPServer("test", "test")
	RegisterTools(s, NewClient(srv.URL))
	return s
}

func callTool(t *testing.T, s *server.MCPServer, name, args string, wantError bool) map[string]any {
	t.Helper()
	var req mcp.CallToolRequest
	req.Params.Name = name
	require.NoError(t, json.Unmarshal([]byte(args), &req.Params.Arguments))
	result, err := s.GetTool(name).Handler(t.Context(), req)
	require.NoError(t, err)
	content := result.Content[0].(mcp.TextContent).Text
	require.Equal(t, wantError, result.IsError, content)
	if wantError {
		return nil
	}
	var data map[string]any
	require.NoError(t, json.Unmarshal([]byte(content), &data))
	return data
}

func TestMarketCurrentStats(t *testing.T) {
	s := testTools(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.RequestURI() != "/api/rental-offers?max=2000&max_area=150&min=50&part=overview&type=Shop&view=analytics" {
			t.Errorf("wrong query %v", r.URL)
		}
		w.Header().Set("X-Market-View", "analytics")
		_, _ = io.WriteString(w, `{"pricing":{"n":205,"median":13.45},"listing_coverage":{"active":205,"pinned":5},"coverage":[],"vat":[],"districts":[{"name":"Център"}],"trends":[{}],"daily":[],"observed_at":"2026-12-19T15:20:41Z"}`)
	})
	data := callTool(t, s, "get_market_stats", `{"market":"rental","property_type":"Shop","min_area_sqm":50,"max_area_sqm":150,"max_price_eur":2000,"breakdown":"districts"}`, false)
	require.EqualValues(t, 205, data["listing_coverage"].(map[string]any)["active"])
	require.Equal(t, 13.45, data["pricing"].(map[string]any)["median"])
	require.Equal(t, "2026-12-19T15:20:41Z", data["observed_at"])
	require.Contains(t, data, "districts")
	require.NotContains(t, data, "trends")
	require.NotContains(t, data, "daily")
	require.NotContains(t, data, "reduced_listings")
}

func TestMarketInventoryCursor(t *testing.T) {
	s := testTools(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/api/sale-offers" || q.Get("after_source") != "address_sale" || q.Get("after_offer") != "123" || q.Get("district") != "Лозенец" || q.Has("location") {
			t.Errorf("wrong query %v", r.URL)
		}
		w.Header().Set("X-Market-View", "inventory")
		_, _ = io.WriteString(w, `{"offers":[{"offer_id":9007199254740993,"lat":null,"url":"https://example.org/ad","image_urls":["large"]}],"next_offer":{"after_source":"imot_sale","after_offer":"9007199254740993"}}`)
	})
	data := callTool(t, s, "search_offers", `{"market":"sale","district":"Лозенец","after_source":"address_sale","after_offer":"123"}`, false)
	ad := data["offers"].([]any)[0].(map[string]any)
	require.Equal(t, "9007199254740993", ad["offer_id"])
	require.Contains(t, ad, "lat")
	require.NotContains(t, ad, "image_urls")
	require.Equal(t, "imot_sale", data["next_offer"].(map[string]any)["after_source"])
}

func TestMarketChangesCoverage(t *testing.T) {
	for _, test := range []struct {
		body    string
		unknown bool
	}{
		{`"covered":false`, true}, {`"covered":true`, true}, {`"covered":true,"baseline_only":true`, true}, {`"covered":true,"baseline_only":false`, false},
	} {
		s := testTools(t, func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			if q.Get("from") != "2026-03-29T00:00:00+02:00" || q.Get("through") != "2026-03-30T00:00:00+03:00" {
				t.Errorf("wrong dates: %v", q)
			}
			w.Header().Set("X-Market-View", "summary")
			_, _ = io.WriteString(w, `{"events":[],"offers":[],"counts":{},`+test.body+`}`)
		})
		data := callTool(t, s, "get_market_changes", `{"market":"sale","from":"2026-03-29","until":"2026-03-30"}`, false)
		require.Equal(t, test.unknown, data["coverage_note"] != nil)
		if data["covered"] == false {
			require.Nil(t, data["counts"])
		}
	}
}

func TestReadToolsRejectUnsupportedFilters(t *testing.T) {
	s := testTools(t, func(w http.ResponseWriter, r *http.Request) { t.Errorf("unexpected request %v", r.URL) })
	for _, tool := range s.ListTools() {
		require.True(t, *tool.Tool.Annotations.ReadOnlyHint)
		require.False(t, *tool.Tool.Annotations.DestructiveHint)
	}
	for _, args := range []string{
		`{}`, `{"market":"rent"}`, `{"market":"sale","max_price":10}`, `{"market":"sale","limit":21}`,
		`{"market":"sale","district":" "}`, `{"market":"sale","after_source":"imot_sale"}`,
		`{"market":"sale","min_area_sqm":51,"max_area_sqm":50}`, `{"market":"sale","vat":"any"}`,
	} {
		callTool(t, s, "search_offers", args, true)
	}
	callTool(t, s, "get_market_history", `{"market":"sale","location":"mapped"}`, true)
	callTool(t, s, "get_market_changes", `{"market":"rental","from":"2026-12-24","until":"2026-12-23"}`, true)
	callTool(t, s, "get_offer", `{"market":"sale","offer_source":"imot","offer_id":123}`, true)
}

func TestMarketUnavailableIsNotEmpty(t *testing.T) {
	for _, test := range []struct {
		status     int
		view, body string
	}{
		{503, "", "temporary failure"}, {200, "", "{}"}, {200, "inventory", `{"history":[]}`}, {200, "analytics-history", `{}`},
		{200, "analytics-history", `{"history":[{"source":"imot","active":10}]}`},
	} {
		s := testTools(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("pool") != "1" {
				t.Error("multi-source history must pool underlying samples")
			}
			w.Header().Set("X-Market-View", test.view)
			w.WriteHeader(test.status)
			_, _ = io.WriteString(w, test.body)
		})
		callTool(t, s, "get_market_history", `{"market":"rental"}`, true)
	}
}

func TestEventTotals(t *testing.T) {
	var data map[string]any
	require.NoError(t, json.Unmarshal([]byte(`{"daily":[{"label":"cut","count":1},{"label":"cut","count":2}],"previous_daily":[{"label":"cut","count":20}],"scan_days":[{"completed":2,"baselines":1}]}`), &data))
	totals, _ := eventTotals(data)
	require.EqualValues(t, 3, totals["cut"])
	data["previous_daily"] = make([]any, 5998)
	totals, _ = eventTotals(data)
	require.Nil(t, totals)
	data["previous_daily"] = []any{}
	data["daily"] = []any{}
	data["scan_days"] = []any{map[string]any{"completed": 1, "baselines": 1}}
	_, note := eventTotals(data)
	require.Contains(t, note, "First inventories")
	data["scan_days"] = []any{}
	totals, note = eventTotals(data)
	require.Nil(t, totals)
	require.Contains(t, note, "unknown")
}
