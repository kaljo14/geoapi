package app

import (
	"context"
	"fmt"

	"github.com/neofyis/geopulse/internal/generated"
)

func (a *App) GetMetroShapes(ctx context.Context) (*generated.GeoJSONFeatureCollection, error) {
	shapes, err := a.store.GetMetroShapes(ctx)
	if err != nil {
		return nil, fmt.Errorf("get metro shapes: %w", err)
	}
	features := make([]any, 0, len(shapes))
	for _, s := range shapes {
		features = append(features, map[string]any{
			"type": "Feature", "geometry": s.Geometry,
			"properties": map[string]string{
				"line": s.Line, "route_short_name": s.Line, "route_color": s.Color,
				"shape_id": s.ID, "revision": s.Revision, "service_date": s.ServiceDate,
			},
		})
	}
	return &generated.GeoJSONFeatureCollection{Type: "FeatureCollection", Features: features}, nil
}

func (a *App) GetMetroStops(ctx context.Context) (*generated.GeoJSONFeatureCollection, error) {
	stations, err := a.store.GetMetroStations(ctx)
	if err != nil {
		return nil, fmt.Errorf("get metro stations: %w", err)
	}

	features := make([]interface{}, 0, len(stations))
	for _, s := range stations {
		features = append(features, map[string]interface{}{
			"type": "Feature",
			"geometry": map[string]interface{}{
				"type":        "Point",
				"coordinates": []float64{s.StopLon, s.StopLat},
			},
			"properties": map[string]interface{}{
				"stop_id":          s.StopID,
				"stop_name":        s.StopName,
				"line":             s.Line,
				"route_color":      s.RouteColor,
				"route_text_color": s.RouteTextColor,
				"service_date":     s.ServiceDate,
				"revision":         s.Revision,
			},
		})
	}

	return &generated.GeoJSONFeatureCollection{
		Type:     "FeatureCollection",
		Features: features,
	}, nil
}

func (a *App) GetTransitStops(ctx context.Context) (*generated.GeoJSONFeatureCollection, error) {
	stops, err := a.store.GetTransitStops(ctx)
	if err != nil {
		return nil, fmt.Errorf("get transit stops: %w", err)
	}

	features := make([]interface{}, 0, len(stops))
	for _, s := range stops {
		features = append(features, map[string]interface{}{
			"type": "Feature",
			"geometry": map[string]interface{}{
				"type":        "Point",
				"coordinates": []float64{s.StopLon, s.StopLat},
			},
			"properties": map[string]interface{}{
				"stop_id":   s.StopID,
				"stop_name": s.StopName,
				"stop_type": s.StopType,
			},
		})
	}

	return &generated.GeoJSONFeatureCollection{
		Type:     "FeatureCollection",
		Features: features,
	}, nil
}
