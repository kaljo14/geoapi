package metro

import (
	"encoding/json"
	"testing"

	"github.com/neofyis/geopulse/internal/app"
	"github.com/neofyis/geopulse/internal/config"
	"github.com/neofyis/geopulse/internal/store"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestShapeDirections(t *testing.T) {
	db := publicationDB(t)
	metroMigration(t, db, "up")
	ctx := t.Context()
	f := decemberFeed(t)
	require.NoError(t, Publish(ctx, db, f))
	api := app.New(store.New(db), db, &config.Config{}, zap.NewNop())
	result, err := api.GetMetroShapes(ctx)
	require.NoError(t, err)
	require.Len(t, result.Features, 8)
	// The map offsets both shared lines eastbound. The API must still return
	// their two original passenger directions, with no duplicate seam vertex.
	raw, err := json.Marshal(result)
	require.NoError(t, err)
	var data struct {
		Features []struct {
			Properties map[string]string
			Geometry   struct {
				Type        string
				Coordinates [][2]float64
			}
		}
	}
	require.NoError(t, json.Unmarshal(raw, &data))
	for i, feature := range data.Features {
		want := f.Data.Shapes[i]
		require.Equal(t, want.ID, feature.Properties["shape_id"])
		require.Equal(t, want.Line, feature.Properties["line"])
		require.Equal(t, f.Day, feature.Properties["service_date"])
		require.Equal(t, "LineString", feature.Geometry.Type)
		points := feature.Geometry.Coordinates
		require.Len(t, points, len(want.Points))
		require.InDeltaSlice(t, want.Points[0][:], points[0][:], 1e-8)
		require.InDeltaSlice(t, want.Points[len(points)-1][:], points[len(points)-1][:], 1e-8)
	}
}
