package app_test

import (
	"context"
	"errors"
	"math/big"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/neofyis/geopulse/internal/generated"
	"github.com/neofyis/geopulse/internal/mocks"
	"github.com/neofyis/geopulse/internal/store"
)

func TestListPlaces_NoFilter_CallsListPlaces(t *testing.T) {
	ms := mocks.NewMockStore(t)
	ms.EXPECT().ListPlaces(mock.Anything).
		Return([]store.ListPlacesRow{{PlaceID: "p1", Name: "A"}}, nil)

	places, err := newApp(ms).ListPlaces(context.Background(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(places) != 1 || places[0].PlaceId != "p1" {
		t.Errorf("unexpected places: %v", places)
	}
}

func TestListPlaces_CategoryOnly_CallsListPlacesByCategory(t *testing.T) {
	ms := mocks.NewMockStore(t)
	ms.EXPECT().
		ListPlacesByCategory(mock.Anything, pgtype.Text{String: "cafe", Valid: true}).
		Return([]store.ListPlacesByCategoryRow{{PlaceID: "p2", Name: "B"}}, nil)

	places, err := newApp(ms).ListPlaces(context.Background(), "cafe", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(places) != 1 || places[0].PlaceId != "p2" {
		t.Errorf("unexpected places: %v", places)
	}
}

func TestListPlaces_TagOnly_CallsListPlacesByTag(t *testing.T) {
	ms := mocks.NewMockStore(t)
	ms.EXPECT().ListPlacesByTag(mock.Anything, "rooftop").
		Return(nil, nil)

	places, err := newApp(ms).ListPlaces(context.Background(), "", "rooftop")
	require.NoError(t, err)
	require.Equal(t, []generated.Place{}, places)
}

func TestListPlaces_BothFilters_CallsListPlacesByCategoryAndTag(t *testing.T) {
	ms := mocks.NewMockStore(t)
	ms.EXPECT().
		ListPlacesByCategoryAndTag(mock.Anything, store.ListPlacesByCategoryAndTagParams{
			Category: pgtype.Text{String: "cafe", Valid: true},
			Column2:  "rooftop",
		}).
		Return(nil, nil)

	_, err := newApp(ms).ListPlaces(context.Background(), "cafe", "rooftop")
	if err != nil {
		t.Fatal(err)
	}
}

func TestListPlaces_StoreError_ReturnsError(t *testing.T) {
	ms := mocks.NewMockStore(t)
	ms.EXPECT().ListPlaces(mock.Anything).Return(nil, errors.New("db down"))

	_, err := newApp(ms).ListPlaces(context.Background(), "", "")
	if err == nil {
		t.Error("expected error, got nil")
	}
}

func TestPlaceReadsPreserveOptionalValuesAndVisitorStats(t *testing.T) {
	ms := mocks.NewMockStore(t)
	row := store.GetPlaceRow{
		PlaceID: "p1", Name: "Cafe",
		Address:                  pgtype.Text{String: "absent", Valid: false},
		Category:                 pgtype.Text{String: "cafe", Valid: true},
		Delivery:                 pgtype.Bool{Bool: false, Valid: true},
		EstimatedMonthlyVisitors: pgtype.Int4{Int32: 0, Valid: true},
		VisitorLocationScore:     pgtype.Numeric{Int: big.NewInt(375), Exp: -1, Valid: true},
	}
	ms.EXPECT().GetPlace(mock.Anything, "p1").Return(row, nil)
	ms.EXPECT().ListPlacesByTag(mock.Anything, "rooftop").Return([]store.ListPlacesByTagRow{
		store.ListPlacesByTagRow(row), {PlaceID: "p2"},
	}, nil)

	score := 37.5
	want := generated.Place{
		PlaceId: "p1", Name: "Cafe", Category: &row.Category.String, Delivery: &row.Delivery.Bool,
		EstimatedMonthlyVisitors: &row.EstimatedMonthlyVisitors.Int32, VisitorLocationScore: &score,
	}
	a := newApp(ms)
	place, err := a.GetPlace(t.Context(), "p1")
	require.NoError(t, err)
	require.Equal(t, &want, place)
	places, err := a.ListPlaces(t.Context(), "", "rooftop")
	require.NoError(t, err)
	require.Equal(t, []generated.Place{want, {PlaceId: "p2"}}, places)
}

func TestUpdatePlaceReturnsStoredFields(t *testing.T) {
	ms := mocks.NewMockStore(t)
	row := store.UpdatePlaceRow{
		PlaceID: "p1", Name: "Cafe",
		Lat:      pgtype.Float8{Float64: 42.7, Valid: true},
		Lng:      pgtype.Float8{Float64: 23.3, Valid: true},
		Category: pgtype.Text{String: "cafe", Valid: true},
		Website:  pgtype.Text{String: "https://example.com", Valid: true},
	}
	ms.EXPECT().UpdatePlace(mock.Anything, store.UpdatePlaceParams{
		PlaceID: row.PlaceID, Name: row.Name, Lat: row.Lat, Lng: row.Lng, Category: row.Category,
	}).Return(row, nil)

	place, err := newApp(ms).UpdatePlace(t.Context(), row.PlaceID, generated.UpdatePlaceRequest{
		Name: row.Name, Lat: 42.7, Lng: 23.3, Category: &row.Category.String,
	})
	require.NoError(t, err)
	require.Equal(t, &generated.Place{
		PlaceId: "p1", Name: "Cafe", Lat: 42.7, Lng: 23.3,
		Category: &row.Category.String, Website: &row.Website.String,
	}, place)
}

func TestCreatePlace_GeneratesManualPlaceID(t *testing.T) {
	ms := mocks.NewMockStore(t)
	ms.EXPECT().
		CreatePlace(mock.Anything, mock.MatchedBy(func(arg store.CreatePlaceParams) bool {
			return strings.HasPrefix(arg.PlaceID, "manual_")
		})).
		RunAndReturn(func(_ context.Context, arg store.CreatePlaceParams) (store.CreatePlaceRow, error) {
			return store.CreatePlaceRow{PlaceID: arg.PlaceID, Name: arg.Name}, nil
		})

	cat := "cafe"
	place, err := newApp(ms).CreatePlace(context.Background(), generated.CreatePlaceRequest{
		Name:     "Test",
		Lat:      42.7,
		Lng:      23.3,
		Category: &cat,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(place.PlaceId, "manual_") {
		t.Errorf("expected place_id with 'manual_' prefix, got %q", place.PlaceId)
	}
}
