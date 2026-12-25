package store

import (
	"context"
	"encoding/json"
)

// Store extends the sqlc-generated Querier with hand-written raw queries.
type Store interface {
	Querier
	GetSaturation(ctx context.Context, p SaturationParams) (SaturationRow, error)
	GetHeatmap(ctx context.Context, p HeatmapParams) ([]HeatmapRow, error)
	BulkUpsertNodes(ctx context.Context, nodes []OSMNode) error
	BulkUpsertEdges(ctx context.Context, edges []OSMEdge) error
	BulkUpsertPOIs(ctx context.Context, pois []OSMPOI) error
	ComputeWalkScores(ctx context.Context) ([]NodeScore, error)
	UpdateNodeWalkScores(ctx context.Context, scores []NodeScore) error
	PropagateEdgeScores(ctx context.Context) error
	PublishNeighborhoods(ctx context.Context, body []byte, revision string) error
	GetNeighborhoodContext(ctx context.Context, lng, lat float64) (json.RawMessage, error)
	ListNeighborhoodNames(ctx context.Context) ([]string, error)
	ListParkingZones(ctx context.Context) ([]ParkingZone, error)
	ParkingZonesGeoJSON(ctx context.Context) (json.RawMessage, error)
	GetMetroShapes(ctx context.Context) ([]MetroShapeRow, error)
	GetMetroStations(ctx context.Context) ([]MetroStationRow, error)
	GetTransitStops(ctx context.Context) ([]TransitStopRow, error)
}

var _ Store = (*Queries)(nil)
