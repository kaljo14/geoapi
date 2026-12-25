package mcp

import (
	"context"
	"encoding/json"
	"math"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// RegisterTools adds all GeoPulse tools to the MCP server.
func RegisterTools(s *server.MCPServer, client *Client) {
	registerMarketTools(s, client)
	addReadTool(s, transitTool(), transitHandler(client))
	addReadTool(s, searchPlacesTool(), searchPlacesHandler(client))
	addReadTool(s, saturationTool(), saturationHandler(client))
	addReadTool(s, heatmapTool(), heatmapHandler(client))
	addReadTool(s, locationContextTool(), locationContextHandler(client))
	addReadTool(s, retailListingsTool(), retailListingsHandler(client))
}

// --- get_saturation ---

func saturationTool() mcp.Tool {
	return mcp.NewTool("get_saturation",
		mcp.WithDescription(
			"Exploratory saturation model. Use search_places for dated evidence. "+
				"Получаване на насищане от конкуренция на определена локация. "+
				"Returns competitor_count, density_per_km2, and score within the given radius.",
		),
		mcp.WithNumber("lat", mcp.Min(-90), mcp.Max(90),
			mcp.Required(),
			mcp.Description("Latitude (географска ширина). Example: 42.6907"),
		),
		mcp.WithNumber("lng", mcp.Min(-180), mcp.Max(180),
			mcp.Required(),
			mcp.Description("Longitude (географска дължина). Example: 23.3196"),
		),
		mcp.WithNumber("radius_meters", mcp.Min(1), mcp.Max(10000),
			mcp.Description("Search radius in meters (default 500). Радиус на търсене в метри."),
		),
		mcp.WithString("category",
			mcp.Description("Filter competitors by category, e.g. 'barbershop'. Категория за филтриране."),
		),
	)
}

func saturationHandler(client *Client) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		lat, err := req.RequireFloat("lat")
		if err != nil {
			return mcp.NewToolResultError("lat is required"), nil
		}
		lng, err := req.RequireFloat("lng")
		if err != nil {
			return mcp.NewToolResultError("lng is required"), nil
		}
		radius := req.GetFloat("radius_meters", 500)
		category := req.GetString("category", "")

		data, err := client.GetSaturation(ctx, lat, lng, radius, category)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return jsonResult(data)
	}
}

// --- get_opportunity_heatmap ---

func heatmapTool() mcp.Tool {
	return mcp.NewTool("get_opportunity_heatmap",
		mcp.WithDescription(
			"Get a grid of opportunity scores for an area. Each cell has an anchor_score "+
				"(transit proximity), comp_penalty (existing competitors), and composite score. "+
				"Exploratory model only. These scores do not establish demand, actual traffic or business success.",
		),
		mcp.WithNumber("min_lat", mcp.Min(-90), mcp.Max(90), mcp.Required(), mcp.Description("South boundary latitude")),
		mcp.WithNumber("min_lng", mcp.Min(-180), mcp.Max(180), mcp.Required(), mcp.Description("West boundary longitude")),
		mcp.WithNumber("max_lat", mcp.Min(-90), mcp.Max(90), mcp.Required(), mcp.Description("North boundary latitude")),
		mcp.WithNumber("max_lng", mcp.Min(-180), mcp.Max(180), mcp.Required(), mcp.Description("East boundary longitude")),
		mcp.WithNumber("cell_size", mcp.Min(0.0001),
			mcp.Description("Grid cell size in degrees (default 0.005 ≈ 500m). Размер на клетката."),
		),
		mcp.WithString("category",
			mcp.Description("Filter competitors by category. Категория за филтриране."),
		),
	)
}

func heatmapHandler(client *Client) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		minLat, err := req.RequireFloat("min_lat")
		if err != nil {
			return mcp.NewToolResultError("min_lat is required"), nil
		}
		minLng, err := req.RequireFloat("min_lng")
		if err != nil {
			return mcp.NewToolResultError("min_lng is required"), nil
		}
		maxLat, err := req.RequireFloat("max_lat")
		if err != nil {
			return mcp.NewToolResultError("max_lat is required"), nil
		}
		maxLng, err := req.RequireFloat("max_lng")
		if err != nil {
			return mcp.NewToolResultError("max_lng is required"), nil
		}
		cellSize := req.GetFloat("cell_size", 0.005)
		category := req.GetString("category", "")

		if maxLat <= minLat || maxLng <= minLng || math.Ceil((maxLat-minLat)/cellSize)*math.Ceil((maxLng-minLng)/cellSize) > 250 {
			return mcp.NewToolResultError("provide ordered bounds for up to 250 grid cells"), nil
		}
		data, err := client.GetHeatmap(ctx, minLat, minLng, maxLat, maxLng, cellSize, category)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return jsonResult(data)
	}
}

// --- get_location_context ---

func locationContextTool() mcp.Tool {
	return mcp.NewTool("get_location_context",
		mcp.WithDescription(
			"Get available SofiaPlan layers for a location in Sofia: zoning, metro catchment, "+
				"demographics, flood risk, building density, walkability, and more when present. Dates vary by layer. "+
				"Пълен градски контекст за локация в София.",
		),
		mcp.WithNumber("lat", mcp.Min(-90), mcp.Max(90), mcp.Required(), mcp.Description("Latitude (географска ширина)")),
		mcp.WithNumber("lng", mcp.Min(-180), mcp.Max(180), mcp.Required(), mcp.Description("Longitude (географска дължина)")),
	)
}

func locationContextHandler(client *Client) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		lat, err := req.RequireFloat("lat")
		if err != nil {
			return mcp.NewToolResultError("lat is required"), nil
		}
		lng, err := req.RequireFloat("lng")
		if err != nil {
			return mcp.NewToolResultError("lng is required"), nil
		}

		data, err := client.GetLocationContext(ctx, lat, lng)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return jsonResult(data)
	}
}

// --- list_retail_listings ---

func retailListingsTool() mcp.Tool {
	return mcp.NewTool("list_retail_listings",
		mcp.WithDescription(
			"Manual retail records only. Lease/sale and current availability unverified. For portal ads use search_offers. "+
				"Ръчно добавени обекти в София. "+
				"Returns title, address, size_sqm, price_eur, lat/lng, listing_url.",
		),
	)
}

func retailListingsHandler(client *Client) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		data, err := client.ListRetailListings(ctx)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return jsonResult(data)
	}
}

// jsonResult converts a JSON value to a text tool result.
func jsonResult(data any) (*mcp.CallToolResult, error) {
	encoded, err := json.Marshal(data)
	if err != nil {
		return mcp.NewToolResultError("failed to format response"), nil
	}
	return mcp.NewToolResultText(string(encoded)), nil
}
