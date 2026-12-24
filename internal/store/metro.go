package store

import (
	"context"
	"encoding/json"
	"fmt"
)

type MetroShapeRow struct {
	Line, ID, Color, Revision, ServiceDate string
	Geometry                               json.RawMessage
}

// Tiles use the same orientation along the common track. Reassemble the
// ordered segments in passenger direction for the GeoJSON API.
func (q *Queries) GetMetroShapes(ctx context.Context) ([]MetroShapeRow, error) {
	rows, err := q.db.Query(ctx, `
 WITH paths AS (
    SELECT s.line, s.shape_id, s.color, v.id, v.service_date, s.reversed,
           ST_MakeLine(s.geometry ORDER BY s.shared DESC) AS path
    FROM metro_publication p
    JOIN metro_snapshots v ON v.id=p.active
    JOIN metro_segments s ON s.snapshot_id=v.id
    GROUP BY s.line, s.shape_id, s.color, v.id, v.service_date, s.reversed
 )
 SELECT line, shape_id, ltrim(color,'#'), id::text, to_char(service_date,'YYYY-MM-DD'),
        ST_AsGeoJSON(CASE WHEN reversed THEN ST_Reverse(path) ELSE path END)::json
 FROM paths ORDER BY line, shape_id`)
	if err != nil {
		return nil, fmt.Errorf("query metro shapes: %w", err)
	}
	defer rows.Close()
	var items []MetroShapeRow
	for rows.Next() {
		var r MetroShapeRow
		if err := rows.Scan(&r.Line, &r.ID, &r.Color, &r.Revision, &r.ServiceDate, &r.Geometry); err != nil {
			return nil, fmt.Errorf("scan metro shape: %w", err)
		}
		items = append(items, r)
	}
	return items, rows.Err()
}

type MetroStationRow struct {
	StopID         string
	StopName       string
	StopLat        float64
	StopLon        float64
	Line           string
	RouteColor     string
	RouteTextColor string
	ServiceDate    string
	Revision       string
}

const metroStationsSQL = `
SELECT s.stop_id, s.stop_name, ST_Y(s.geom) AS stop_lat, ST_X(s.geom) AS stop_lon,
       s.line, s.route_color, s.route_text_color,
       to_char(v.service_date,'YYYY-MM-DD') AS service_date, v.id::text AS revision
FROM metro_publication p
JOIN metro_snapshots v ON v.id=p.active
JOIN metro_stations s ON s.snapshot_id=v.id
UNION ALL
SELECT stop_id, stop_name, ST_Y(geom), ST_X(geom), line,
       route_color, route_text_color, '', ''
FROM metro_legacy_stations WHERE (SELECT active IS NULL FROM metro_publication)
ORDER BY line, stop_name
`

func (q *Queries) GetMetroStations(ctx context.Context) ([]MetroStationRow, error) {
	rows, err := q.db.Query(ctx, metroStationsSQL)
	if err != nil {
		return nil, fmt.Errorf("get metro stations: %w", err)
	}
	defer rows.Close()

	var items []MetroStationRow
	for rows.Next() {
		var r MetroStationRow
		if err := rows.Scan(&r.StopID, &r.StopName, &r.StopLat, &r.StopLon, &r.Line, &r.RouteColor, &r.RouteTextColor, &r.ServiceDate, &r.Revision); err != nil {
			return nil, fmt.Errorf("scan metro station: %w", err)
		}
		items = append(items, r)
	}
	return items, rows.Err()
}

type TransitStopRow struct {
	StopID   string
	StopName string
	StopLat  float64
	StopLon  float64
	StopType string // "bus", "tram", "trolleybus", "other"
}

const transitStopsSQL = `
SELECT
    stop_id,
    COALESCE(stop_name, '') AS stop_name,
    ST_Y(geom)::float8 AS stop_lat,
    ST_X(geom)::float8 AS stop_lon,
    CASE
        WHEN stop_id LIKE 'A%' THEN 'bus'
        WHEN stop_id LIKE 'TM%' THEN 'tram'
        WHEN stop_id LIKE 'TB%' THEN 'trolleybus'
        ELSE 'other'
    END AS stop_type
FROM gtfs_stops
WHERE geom IS NOT NULL
ORDER BY stop_name
`

func (q *Queries) GetTransitStops(ctx context.Context) ([]TransitStopRow, error) {
	rows, err := q.db.Query(ctx, transitStopsSQL)
	if err != nil {
		return nil, fmt.Errorf("get transit stops: %w", err)
	}
	defer rows.Close()

	var items []TransitStopRow
	for rows.Next() {
		var r TransitStopRow
		if err := rows.Scan(&r.StopID, &r.StopName, &r.StopLat, &r.StopLon, &r.StopType); err != nil {
			return nil, fmt.Errorf("scan transit stop: %w", err)
		}
		items = append(items, r)
	}
	return items, rows.Err()
}
