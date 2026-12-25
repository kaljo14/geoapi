package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// Keep the model-facing units explicit. Only fields in a tool's schema can
// reach the API. In particular the model cannot choose paths or raw filters.
var marketParams = map[string]string{
	"property_type": "type", "min_area_sqm": "min", "max_area_sqm": "max_area",
	"min_price_eur": "min_price", "max_price_eur": "max",
	"min_eur_sqm": "min_rate", "max_eur_sqm": "rate",
	"offer_id": "offer", "until": "through",
}

func registerMarketTools(s *server.MCPServer, c *Client) {
	market := mcp.WithString("market", mcp.Required(), mcp.Enum("rental", "sale"), mcp.Description("Sofia city, monthly rent or purchase."))
	portals := mcp.Enum("imot", "imoti", "home2u", "address", "bgproperties")
	property := []mcp.ToolOption{
		mcp.WithString("property_type", mcp.Description("Exact category from get_market_filters, e.g. Shop, Office, Заведение, 2-bedroom apartment."), mcp.MaxLength(128)),
		mcp.WithString("district", mcp.Description("Exact advertised district, e.g. Лозенец. Use get_market_filters for spellings."), mcp.MaxLength(128)),
		mcp.WithString("source", portals),
		mcp.WithString("vat", mcp.Enum("included", "excluded", "unknown")),
		mcp.WithString("query", mcp.Description("Substring in category, type, district, ad ID or address."), mcp.MaxLength(256)),
	}
	for _, key := range []string{"min_area_sqm", "max_area_sqm", "min_price_eur", "max_price_eur", "min_eur_sqm", "max_eur_sqm"} {
		property = append(property, mcp.WithNumber(key, mcp.Min(0)))
	}
	location := []mcp.ToolOption{mcp.WithString("location", mcp.Enum("mapped", "unmapped"), mcp.Description("Omit to include district-only ads. A pin does not verify an entrance."))}
	period := []mcp.ToolOption{
		mcp.WithString("from", mcp.Description("Inclusive Sofia date YYYY-MM-DD or RFC3339 timestamp.")),
		mcp.WithString("until", mcp.Description("Exclusive Sofia date YYYY-MM-DD or RFC3339 timestamp. Omit both bounds for all scans.")),
	}
	page := []mcp.ToolOption{
		mcp.WithNumber("limit", mcp.Min(1), mcp.Max(20), mcp.MultipleOf(1), mcp.DefaultNumber(5)),
		mcp.WithString("after_source", mcp.Description("Copy both next_offer fields verbatim, including _sale suffix."), mcp.MaxLength(32)),
		mcp.WithString("after_offer", mcp.MaxLength(32)),
	}
	subject := []mcp.ToolOption{
		mcp.WithString("offer_source", mcp.Required(), portals, mcp.Description("Use source from the card, without _sale.")),
		mcp.WithString("offer_id", mcp.Required(), mcp.Pattern("^[1-9][0-9]{0,18}$"), mcp.Description("Exact ad ID as a string.")),
	}
	add := func(name, view, desc string, groups ...[]mcp.ToolOption) {
		opts := []mcp.ToolOption{market, mcp.WithDescription(desc)}
		for _, group := range groups {
			opts = append(opts, group...)
		}
		addReadTool(s, mcp.NewTool(name, opts...), marketHandler(c, view))
	}
	add("get_market_filters", "facets", "Discover active Sofia portal categories and district names before filtering. Includes residential and commercial.")
	add("get_market_stats", "analytics", "Full filtered current inventory, mapped coverage, asking prices and VAT splits. Dates affect only scan coverage, event_counts and distinct reduced_listings, never current inventory or prices. For past prices use get_market_history.", property, location, period, []mcp.ToolOption{
		mcp.WithString("breakdown", mcp.Enum("districts", "by_type"), mcp.Description("Optional full breakdown by district or property type.")),
	})
	add("search_offers", "inventory", "Page through grouped Sofia ads with source URLs and asking terms. Includes unpinned ads. Ordered by source and ID, not price. Use get_market_stats for totals.", property, location, page, []mcp.ToolOption{
		mcp.WithBoolean("archive", mcp.Description("Only inactive or historical ads instead of active.")),
	})
	add("get_market_changes", "summary", "Detected ad events, coverage and full event counts. kind filters the examples only. Counts are events, not distinct ads. Check covered and baseline_only before inferring zero.", property, location, period, []mcp.ToolOption{
		mcp.WithString("kind", mcp.Enum("new", "cut", "increase", "price_changes", "terms_changed", "withdrawn", "relisted")),
		mcp.WithNumber("limit", mcp.Min(1), mcp.Max(8), mcp.MultipleOf(1), mcp.DefaultNumber(5)),
		mcp.WithString("after_time", mcp.Description("Copy both next_event fields verbatim.")),
		mcp.WithString("after_id", mcp.Pattern("^[1-9][0-9]{0,18}$")),
	})
	add("get_offer", "detail", "One portal ad, linked ads, recent events and asking history. Compare only within asking when present. Baselines and changes of terms are not confirmed price cuts.", subject)
	add("compare_offer", "comparables", "Peer asking rates for one ad, same district, category, VAT label and area band. Median withheld below 10 eligible peers. Sample is independent of page size.", subject, page, []mcp.ToolOption{
		mcp.WithString("band", mcp.Enum("10", "20", "30"), mcp.Description("Area tolerance in percent either side. Default 20.")),
	})
	add("get_market_history", "analytics-history", "Daily Sofia snapshot of asking rates, by source or pooled across all portals. Ads are not grouped across portals. Gaps are unknown. Pass next_day as before_day for older pages.", property, period, []mcp.ToolOption{mcp.WithString("before_day", mcp.Description("YYYY-MM-DD, exclusive."))})
	add("get_market_trends", "trends", "Matched same-ad percentage changes by portal and district at the start and end of the period. Check gap and missing_days. Prefer a specific district.", property, period)
}

func marketQuery(view string, args map[string]any) (url.Values, error) {
	q := url.Values{"view": {view}}
	for key, value := range args {
		switch key {
		case "market", "breakdown", "archive":
			continue
		}
		name := marketParams[key]
		if name == "" {
			name = key
		}
		v := fmt.Sprint(value)
		if n, ok := value.(float64); ok {
			v = strconv.FormatFloat(n, 'f', -1, 64)
		}
		if strings.TrimSpace(v) == "" {
			return nil, fmt.Errorf("empty %s", key)
		}
		q.Set(name, v)
	}
	for _, pair := range [][2]string{{"min", "max_area"}, {"min_price", "max"}, {"min_rate", "rate"}} {
		lo, _ := strconv.ParseFloat(q.Get(pair[0]), 64)
		hi, _ := strconv.ParseFloat(q.Get(pair[1]), 64)
		if q.Has(pair[1]) && lo > hi {
			return nil, fmt.Errorf("%s exceeds %s", pair[0], pair[1])
		}
	}
	if q.Has("after_offer") != q.Has("after_source") || q.Has("after_time") != q.Has("after_id") {
		return nil, fmt.Errorf("copy both cursor fields")
	}
	if q.Has("from") || q.Has("through") {
		zone, err := time.LoadLocation("Europe/Sofia")
		if err != nil {
			return nil, err
		}
		var start time.Time
		for _, key := range []string{"from", "through"} {
			if !q.Has(key) {
				continue
			}
			t, err := time.ParseInLocation(time.DateOnly, q.Get(key), zone)
			if err != nil {
				t, err = time.Parse(time.RFC3339Nano, q.Get(key))
			}
			if err != nil {
				return nil, fmt.Errorf("expected Sofia date or RFC3339 timestamp")
			}
			if key == "from" {
				start = t
			} else if !start.IsZero() && !t.After(start) {
				return nil, fmt.Errorf("until must be after from")
			}
			q.Set(key, t.Format(time.RFC3339Nano))
		}
	}
	switch view {
	case "inventory":
		if args["archive"] == true {
			q.Set("view", "archive")
		}
	case "analytics":
		q.Set("part", "overview")
	case "trends":
		q.Set("view", "analytics")
		q.Set("part", "trends")
	case "analytics-history":
		if !q.Has("source") {
			q.Set("pool", "1")
		}
	}
	switch view {
	case "inventory", "summary", "comparables":
		if !q.Has("limit") {
			q.Set("limit", "5")
		}
	}
	return q, nil
}

func marketHandler(c *Client, view string) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		q, err := marketQuery(view, args)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		market := req.GetString("market", "")
		path := "/api/" + market + "-offers"
		var data map[string]any
		if err := c.getContext(ctx, path, q, &data); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if err := projectMarket(view, q, args, data); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		data["request"] = args
		data["endpoint"] = path + "?" + q.Encode()
		data["retrieved_at"] = time.Now().UTC().Format(time.RFC3339)
		data["price_basis"] = map[string]string{"rental": "monthly asking rent", "sale": "asking purchase price"}[market]
		return jsonResult(data)
	}
}

// Older GeoPulse builds may return all analytics parts or omit newer coverage
// flags. Never infer zero changes or a valid pooled sample from absent fields.
func projectMarket(view string, q url.Values, args, data map[string]any) error {
	required := map[string][]string{
		"facets": {"types", "areas"}, "analytics": {"pricing", "listing_coverage", "vat", "coverage"},
		"inventory": {"offers"}, "summary": {"events", "offers", "counts", "covered"},
		"detail": {"offers", "events"}, "comparables": {"offers"},
		"analytics-history": {"history"}, "trends": {"trends"},
	}
	for _, key := range required[view] {
		if data[key] == nil {
			return fmt.Errorf("incomplete %s response: missing %s", view, key)
		}
	}
	delete(data, "scan_progress")
	if source := q.Get("source"); source != "" && data["clocks"] != nil {
		clocks, _ := data["clocks"].(map[string]any)
		data["observed_at"] = clocks[source]
	}
	switch view {
	case "facets":
		areas, _ := data["areas"].([]any)
		names := make([]string, 0, len(areas))
		for _, area := range areas {
			a, _ := area.(map[string]any)
			if name, ok := a["neighborhood"].(string); ok {
				names = append(names, name)
			}
		}
		data["districts"] = names
		delete(data, "areas")
	case "analytics":
		counts, note := eventTotals(data)
		// Avoid returning thousands of chart rows to answer one aggregate question.
		for key := range data {
			switch key {
			case "pricing", "listing_coverage", "vat", "lifecycle", "coverage", "portal_coverage", "reduced_listings", "clocks", "observed_at", "scan_status", "version":
			default:
				if key != args["breakdown"] {
					delete(data, key)
				}
			}
		}
		data["event_counts"], data["event_note"] = counts, note
		data["basis"] = "Latest grouped inventory even if a date window was supplied. Missing is a subset of active. Pricing median, low, high = EUR/m² p50, p25, p75 on n eligible asks. total_median = EUR on total_n. The window only filters activity and scan coverage."
	case "summary":
		data["basis"] = "Counts cover all event kinds before filtering examples or pagination. Active and unplaced are latest inventory. Events follow current grouping."
		switch {
		case data["covered"] != true:
			data["counts"] = nil
			data["coverage_note"] = "No completed scan in this window. Changes unknown."
		case data["baseline_only"] == true:
			data["coverage_note"] = "First inventories only. Only explicit events are known."
		case data["baseline_only"] == nil:
			data["coverage_note"] = "API does not report baseline_only. Missing event counts are unknown."
		}
	case "detail":
		data["basis"] = "At most 100 history points and 50 events. Absence of asking means comparable period unavailable."
	case "comparables":
		if _, ok := data["comparison"]; !ok {
			return fmt.Errorf("missing comparison field")
		}
		data["basis"] = "rate and median are EUR/m². Null comparison means ineligible or absent subject. Null median means insufficient evidence."
	case "analytics-history":
		source := q.Get("source")
		if source == "" {
			source = "all"
		}
		rows, ok := data["history"].([]any)
		if !ok {
			return fmt.Errorf("invalid history")
		}
		for _, row := range rows {
			r, _ := row.(map[string]any)
			if r["source"] != source {
				return fmt.Errorf("API did not return requested history source %s", source)
			}
		}
		data["basis"] = "Last completed scan per Sofia day per portal. No cross-portal grouping. Any gap means unknown. Median is EUR/m² on n eligible ads."
	case "trends":
		for key := range data {
			if key != "trends" && key != "version" {
				delete(data, key)
			}
		}
		data["basis"] = "median_net is percent change on matched ads. Never combine portal medians. Gap means unavailable."
	}
	if cards, ok := data["offers"].([]any); ok {
		for _, card := range cards {
			ad, _ := card.(map[string]any)
			delete(ad, "image_urls")
			delete(ad, "image_url")
			delete(ad, "resolution")
			if view != "detail" {
				delete(ad, "history")
			}
			if id, ok := ad["offer_id"].(json.Number); ok {
				ad["offer_id"] = id.String()
			}
		}
	}
	return nil
}

// Analytics uses the same event labels as summary. The daily series and the
// previous period share SQL row caps. Never add up a possibly truncated series.
func eventTotals(data map[string]any) (map[string]int64, string) {
	daily, ok := data["daily"].([]any)
	previous, _ := data["previous_daily"].([]any)
	scans, haveScans := data["scan_days"].([]any)
	previousScans, _ := data["previous_scan_days"].([]any)
	if !ok || !haveScans || len(daily)+len(previous) >= 6000 || len(scans)+len(previousScans) >= 3000 {
		return nil, "Incomplete daily series. Use get_market_changes or a shorter period."
	}
	var completed, baselines int64
	for _, item := range scans {
		row, _ := item.(map[string]any)
		n, err := strconv.ParseInt(fmt.Sprint(row["completed"]), 10, 64)
		b, errB := strconv.ParseInt(fmt.Sprint(row["baselines"]), 10, 64)
		if err != nil || errB != nil || n < 0 || b < 0 || b > n {
			return nil, "Scan coverage unavailable."
		}
		completed += n
		baselines += b
	}
	if completed == 0 {
		return nil, "No completed scans. Changes unknown."
	}
	counts := map[string]int64{}
	for _, item := range daily {
		row, _ := item.(map[string]any)
		label, _ := row["label"].(string)
		n, err := strconv.ParseInt(fmt.Sprint(row["count"]), 10, 64)
		if err != nil || n < 0 || label == "" {
			return nil, "Incomplete event data."
		}
		counts[label] += n
	}
	if baselines == completed {
		return counts, "First inventories only. Only explicit events are known."
	}
	return counts, "Detected events across completed scans. Omitted kinds had no recorded events. Check portal coverage for gaps."
}
