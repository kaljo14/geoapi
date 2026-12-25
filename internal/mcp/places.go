package mcp

import (
	"context"

	"math"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func searchPlacesTool() mcp.Tool {
	return mcp.NewTool("search_places",
		mcp.WithDescription("Count and page Sofia business records marked OPERATIONAL with usable coordinates. "+
			"Supply lat and lng for nearest first within a straight-line radius. Coverage and latest scrape are for the category/tag before radius filtering. "+
			"Report the date and gaps. No data or zero nearby records cannot establish that competitors are absent."),
		mcp.WithString("category", mcp.MinLength(1), mcp.MaxLength(128), mcp.Description("Exact category, e.g. 'grocery store', 'gym', 'barbershop' or 'carwash'.")),
		mcp.WithString("tag", mcp.MinLength(1), mcp.MaxLength(128), mcp.Description("Optional single tag, e.g. 'big-chains'.")),
		mcp.WithNumber("lat", mcp.Description("Latitude of the site in Sofia."), mcp.Min(-90), mcp.Max(90)),
		mcp.WithNumber("lng", mcp.Description("Longitude of the site in Sofia."), mcp.Min(-180), mcp.Max(180)),
		mcp.WithNumber("radius_meters", mcp.Description("Only with lat and lng. Defaults to 500 m."), mcp.Min(1), mcp.Max(10000)),
		mcp.WithNumber("limit", mcp.DefaultNumber(10), mcp.MultipleOf(1), mcp.Min(1), mcp.Max(25)),
		mcp.WithNumber("offset", mcp.DefaultNumber(0), mcp.MultipleOf(1), mcp.Min(0)),
	)
}

type placeSearch struct {
	Category string   `json:"category,omitempty"`
	Tag      string   `json:"tag,omitempty"`
	Lat      *float64 `json:"lat,omitempty"`
	Lng      *float64 `json:"lng,omitempty"`
	Radius   *float64 `json:"radius_meters,omitempty"`
	Limit    int      `json:"limit"`
	Offset   int      `json:"offset"`
}

// Only expose fields needed to identify and verify a record. In particular,
// reviews, photos, and phone numbers make the raw response very large.
type placeRecord struct {
	ID        string     `json:"place_id"`
	Name      string     `json:"name"`
	Category  string     `json:"category"`
	Address   string     `json:"address,omitempty"`
	Lat       float64    `json:"lat"`
	Lng       float64    `json:"lng"`
	Status    string     `json:"business_status"`
	Rating    float64    `json:"rating,omitempty"`
	MapURL    string     `json:"google_maps_url,omitempty"`
	ScrapedAt *time.Time `json:"scraped_at"`
	Distance  *float64   `json:"distance_meters,omitempty"`
}

func searchPlacesHandler(client *Client) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		q := placeSearch{Limit: 10}
		if err := req.BindArguments(&q); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if q.Limit < 1 || q.Limit > 25 || q.Offset < 0 {
			return mcp.NewToolResultError("use limit 1–25 and a nonnegative offset"), nil
		}
		if q.Lat != nil || q.Lng != nil || q.Radius != nil {
			if q.Lat == nil || q.Lng == nil || !usablePoint(*q.Lat, *q.Lng) {
				return mcp.NewToolResultError("provide valid nonzero lat and lng together for a radius search"), nil
			}
			if q.Radius == nil {
				radius := 500.0
				q.Radius = &radius
			}
			if *q.Radius < 1 || *q.Radius > 10000 {
				return mcp.NewToolResultError("radius_meters must be between 1 and 10000"), nil
			}
		}
		params := url.Values{}
		if q.Category != "" {
			params.Set("category", q.Category)
		}
		if q.Tag != "" {
			// The API matches tags with SQL LIKE. Reject wildcard searches.
			if strings.ContainsAny(q.Tag, `%,_\`) {
				return mcp.NewToolResultError("provide one literal tag without wildcards"), nil
			}
			params.Set("tag", q.Tag)
		}
		var records []placeRecord
		if err := client.getContext(ctx, "/api/places", params, &records); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return jsonResult(q.page(records))
	}
}

// Match compareCategory in useLocationComparison.ts, including zero as
// the API's missing-coordinate sentinel and buildingPicker.ts's distance.
func usablePoint(lat, lng float64) bool {
	return lat != 0 && lng != 0 && math.Abs(lat) <= 90 && math.Abs(lng) <= 180
}

func distanceMeters(lat, lng, otherLat, otherLng float64) float64 {
	const rad = math.Pi / 180
	x := (otherLng - lng) * math.Cos((lat+otherLat)*rad/2)
	return math.Hypot(x, otherLat-lat) * rad * 6371000
}

func (q placeSearch) page(records []placeRecord) map[string]any {
	var latest *time.Time
	usable := 0
	matches := make([]placeRecord, 0)
	categories := map[string]int{}
	for _, p := range records {
		if p.Status != "OPERATIONAL" || !usablePoint(p.Lat, p.Lng) {
			continue
		}
		usable++
		categories[p.Category]++
		if p.ScrapedAt != nil && (latest == nil || p.ScrapedAt.After(*latest)) {
			latest = p.ScrapedAt
		}
		if q.Lat != nil {
			d := distanceMeters(*q.Lat, *q.Lng, p.Lat, p.Lng)
			if d > *q.Radius {
				continue
			}
			p.Distance = &d
		}
		matches = append(matches, p)
	}
	sort.Slice(matches, func(i, j int) bool {
		a, b := matches[i], matches[j]
		if q.Lat != nil && *a.Distance != *b.Distance {
			return *a.Distance < *b.Distance
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.ID < b.ID
	})
	start := min(q.Offset, len(matches))
	end := min(start+q.Limit, len(matches))
	page := matches[start:end]
	for _, p := range page {
		if p.Distance != nil {
			*p.Distance = math.Round(*p.Distance)
		}
	}
	result := map[string]any{
		"source": "/api/places", "query": q, "status": "ready",
		"source_records": len(records), "usable_records": usable, "latest_scraped_at": latest,
		"total": len(matches), "next_offset": nil, "places": page,
		"coverage": "Recorded operational businesses with coordinates. Data may be incomplete or stale.",
	}
	if q.Category == "" {
		result["usable_by_category_before_radius"] = categories
	}
	if usable == 0 {
		result["status"], result["total"] = "no_data", nil
	}
	if end < len(matches) {
		result["next_offset"] = end
	}
	return result
}
