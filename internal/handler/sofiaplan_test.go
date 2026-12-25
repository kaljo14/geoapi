package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/neofyis/geopulse/internal/app"
	"github.com/neofyis/geopulse/internal/generated"
	"github.com/neofyis/geopulse/internal/mocks"
	"github.com/neofyis/geopulse/internal/store"
)

func TestSofiaPlanContextOmitsUnknownLayers(t *testing.T) {
	s := mocks.NewMockStore(t)
	service := app.New(s, nil, nil, zap.NewNop())
	t.Cleanup(service.Shutdown)
	router := generated.Handler(generated.NewStrictHandler(NewHandler(service, zap.NewNop()), nil))
	for _, tc := range []struct {
		data            json.RawMessage
		hasNeighborhood bool
	}{
		{nil, false},
		{[]byte(`null`), false},
		{[]byte(`{"kvname":"Тест"}`), true},
	} {
		s.EXPECT().GetNeighborhoodContext(mock.Anything, 23.32, 42.69).Return(tc.data, nil).Once()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/sofiaplan/context?lat=42.69&lng=23.32", nil))
		require.Equal(t, http.StatusOK, w.Code)
		var result map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		require.Equal(t, 42.69, result["lat"])
		require.Equal(t, 23.32, result["lng"])
		require.NotContains(t, result, "in_metro_catchment")
		if tc.hasNeighborhood {
			require.Len(t, result, 3)
			require.Contains(t, result["neighborhood_properties"], "kvname")
		} else {
			require.Len(t, result, 2)
		}
	}
}

func TestSofiaPlanTriggerStatus(t *testing.T) {
	service := app.New(mocks.NewMockStore(t), nil, nil, zap.NewNop())
	t.Cleanup(service.Shutdown)
	router := generated.Handler(generated.NewStrictHandler(NewHandler(service, zap.NewNop()), nil))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/sofiaplan/import?layer=sofiaplan_property_prices", nil))
	require.Equal(t, http.StatusBadRequest, w.Code)
	var problem generated.ErrorResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &problem))
	require.NotEmpty(t, problem.Error)

	// Stub accepted imports to keep this test independent of the public network.
	accepted := mocks.NewMockService(t)
	router = generated.Handler(generated.NewStrictHandler(NewHandler(accepted, zap.NewNop()), nil))
	for _, layer := range []string{"", "sofiaplan_neighborhoods"} {
		accepted.EXPECT().ImportSofiaplan(mock.Anything, layer).Return(nil).Once()
		w = httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/sofiaplan/import?layer="+layer, nil))
		require.Equal(t, http.StatusAccepted, w.Code)
	}
}

func TestDeprecatedHeatmapRetainsResponse(t *testing.T) {
	s := mocks.NewMockStore(t)
	s.EXPECT().GetHeatmap(mock.Anything, mock.Anything).Return([]store.HeatmapRow{
		{Lat: 42.69, Lng: 23.32, AnchorScore: 50, CompPenalty: 20},
	}, nil).Once()
	service := app.New(s, nil, nil, zap.NewNop())
	t.Cleanup(service.Shutdown)
	router := generated.Handler(generated.NewStrictHandler(NewHandler(service, zap.NewNop()), nil))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/heatmap?min_lat=42.68&min_lng=23.3&max_lat=42.72&max_lng=23.35", nil))
	require.Equal(t, http.StatusOK, w.Code)
	require.JSONEq(t, `[{"lat":42.69,"lng":23.32,"anchor_score":50,"comp_penalty":20,"score":30}]`, w.Body.String())
}
