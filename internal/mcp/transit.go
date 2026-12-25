package mcp

import (
	"context"

	"math"
	"slices"
	"sort"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func transitTool() mcp.Tool {
	return mcp.NewTool("search_transit",
		mcp.WithDescription("Find Sofia stop IDs by straight-line distance from a point. Surface includes bus, tram and trolleybus. No service dates, timetables or walking routes."),
		mcp.WithString("mode", mcp.Required(), mcp.Enum("metro", "surface")),
		mcp.WithNumber("lat", mcp.Required(), mcp.Min(-90), mcp.Max(90)),
		mcp.WithNumber("lng", mcp.Required(), mcp.Min(-180), mcp.Max(180)),
		mcp.WithNumber("radius_meters", mcp.Min(1), mcp.Max(10000), mcp.DefaultNumber(500)),
		mcp.WithNumber("limit", mcp.Min(1), mcp.Max(25), mcp.MultipleOf(1), mcp.DefaultNumber(10)),
	)
}

type transitStop struct {
	ID       string   `json:"stop_id"`
	Name     string   `json:"stop_name"`
	Type     string   `json:"stop_type,omitempty"`
	Lines    []string `json:"lines,omitempty"`
	Lat      float64  `json:"lat"`
	Lng      float64  `json:"lng"`
	Distance float64  `json:"distance_meters"`
}

func transitHandler(client *Client) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		mode := req.GetString("mode", "")
		lat, lng := req.GetFloat("lat", 0), req.GetFloat("lng", 0)
		radius, limit := req.GetFloat("radius_meters", 500), req.GetInt("limit", 10)
		path := map[string]string{"metro": "/api/metro/stops", "surface": "/api/metro/transit-stops"}[mode]
		if path == "" || !usablePoint(lat, lng) || radius < 1 || radius > 10000 || limit < 1 || limit > 25 {
			return mcp.NewToolResultError("provide mode metro or surface, valid coordinates, radius 1–10000 m and limit 1–25"), nil
		}
		var data struct {
			Features []struct {
				Geometry struct {
					Type        string
					Coordinates []float64
				}
				Properties struct {
					transitStop
					Line string
				}
			}
		}
		if err := client.getContext(ctx, path, nil, &data); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		// Metro emits one feature per station and line. The mixed surface
		// endpoint also includes metro points classified as "other".
		byID := make(map[string]transitStop)
		for _, f := range data.Features {
			stop, xy := f.Properties.transitStop, f.Geometry.Coordinates
			if stop.ID == "" || f.Geometry.Type != "Point" || len(xy) < 2 || !usablePoint(xy[1], xy[0]) {
				continue
			}
			if mode == "surface" && stop.Type != "bus" && stop.Type != "tram" && stop.Type != "trolleybus" {
				continue
			}
			stop.Lat, stop.Lng = xy[1], xy[0]
			stop.Lines = byID[stop.ID].Lines
			if line := f.Properties.Line; line != "" && !slices.Contains(stop.Lines, line) {
				stop.Lines = append(stop.Lines, line)
			}
			byID[stop.ID] = stop
		}
		near := make([]transitStop, 0)
		for _, stop := range byID {
			stop.Distance = distanceMeters(lat, lng, stop.Lat, stop.Lng)
			if stop.Distance <= radius {
				slices.Sort(stop.Lines)
				near = append(near, stop)
			}
		}
		sort.Slice(near, func(i, j int) bool {
			if near[i].Distance == near[j].Distance {
				return near[i].ID < near[j].ID
			}
			return near[i].Distance < near[j].Distance
		})
		stops := near[:min(limit, len(near))]
		for i := range stops {
			stops[i].Distance = math.Round(stops[i].Distance)
		}
		result := map[string]any{
			"source": path, "mode": mode, "lat": lat, "lng": lng, "radius_meters": radius,
			"source_records": len(data.Features), "usable_stop_ids": len(byID),
			"status": "ready", "total": len(near), "stops": stops,
			"coverage": "Distinct stop IDs can share a platform. Straight-line distances. Source date unknown and current service unverified.",
		}
		if len(byID) == 0 {
			result["status"], result["total"] = "no_data", nil
		}
		return jsonResult(result)
	}
}
