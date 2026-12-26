package app

import (
	"github.com/neofyis/geopulse/internal/generated"
	"github.com/neofyis/geopulse/internal/store"
)

// sqlc generates a distinct type for each query with the same projection.
// Converting to ListPlacesRow keeps the shared mapping checked at compile time.
type placeListRow interface {
	store.ListPlacesRow | store.ListPlacesByCategoryRow |
		store.ListPlacesByTagRow | store.ListPlacesByCategoryAndTagRow
}

func placesFromRows[T placeListRow](rows []T) []generated.Place {
	places := make([]generated.Place, len(rows))
	for i := range rows {
		places[i] = placeFromReadRow(store.ListPlacesRow(rows[i]))
	}
	return places
}

func placeFromReadRow(r store.ListPlacesRow) generated.Place {
	return generated.Place{
		PlaceId:                  r.PlaceID,
		Name:                     r.Name,
		Address:                  pstr(r.Address),
		Lat:                      r.Lat.Float64,
		Lng:                      r.Lng.Float64,
		Rating:                   pf64(r.Rating),
		BusinessStatus:           pstr(r.BusinessStatus),
		Category:                 pstr(r.Category),
		Website:                  pstr(r.Website),
		FormattedPhoneNumber:     pstr(r.FormattedPhoneNumber),
		InternationalPhoneNumber: pstr(r.InternationalPhoneNumber),
		OpeningHours:             pstr(r.OpeningHours),
		Reviews:                  pstr(r.Reviews),
		EditorialSummary:         pstr(r.EditorialSummary),
		Photos:                   pstr(r.Photos),
		Types:                    pstr(r.Types),
		PriceLevel:               pint32(r.PriceLevel),
		UserRatingsTotal:         pint32(r.UserRatingsTotal),
		UtcOffsetMinutes:         pint32(r.UtcOffsetMinutes),
		GoogleMapsUrl:            pstr(r.GoogleMapsUrl),
		IconUrl:                  pstr(r.IconUrl),
		CurbsidePickup:           pbool(r.CurbsidePickup),
		Delivery:                 pbool(r.Delivery),
		DineIn:                   pbool(r.DineIn),
		Reservable:               pbool(r.Reservable),
		Takeout:                  pbool(r.Takeout),
		WheelchairAccessible:     pbool(r.WheelchairAccessible),
		Tags:                     pstr(r.Tags),
		ScrapedAt:                ptime(r.ScrapedAt),
		EstimatedMonthlyVisitors: pint32(r.EstimatedMonthlyVisitors),
		VisitorLocationScore:     pnumeric(r.VisitorLocationScore),
	}
}

// Create and update return a different projection without visitor statistics.
func placeFromWriteRow(r store.CreatePlaceRow) generated.Place {
	return generated.Place{
		PlaceId:                  r.PlaceID,
		Name:                     r.Name,
		Address:                  pstr(r.Address),
		Lat:                      r.Lat.Float64,
		Lng:                      r.Lng.Float64,
		Rating:                   pf64(r.Rating),
		BusinessStatus:           pstr(r.BusinessStatus),
		Category:                 pstr(r.Category),
		Website:                  pstr(r.Website),
		FormattedPhoneNumber:     pstr(r.FormattedPhoneNumber),
		InternationalPhoneNumber: pstr(r.InternationalPhoneNumber),
		OpeningHours:             pstr(r.OpeningHours),
		Reviews:                  pstr(r.Reviews),
		EditorialSummary:         pstr(r.EditorialSummary),
		Photos:                   pstr(r.Photos),
		Types:                    pstr(r.Types),
		PriceLevel:               pint32(r.PriceLevel),
		UserRatingsTotal:         pint32(r.UserRatingsTotal),
		UtcOffsetMinutes:         pint32(r.UtcOffsetMinutes),
		GoogleMapsUrl:            pstr(r.GoogleMapsUrl),
		IconUrl:                  pstr(r.IconUrl),
		CurbsidePickup:           pbool(r.CurbsidePickup),
		Delivery:                 pbool(r.Delivery),
		DineIn:                   pbool(r.DineIn),
		Reservable:               pbool(r.Reservable),
		Takeout:                  pbool(r.Takeout),
		WheelchairAccessible:     pbool(r.WheelchairAccessible),
		Tags:                     pstr(r.Tags),
		ScrapedAt:                ptime(r.ScrapedAt),
	}
}
