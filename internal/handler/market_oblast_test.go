package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestSettlementNames(t *testing.T) {
	for _, name := range []string{"Kostinbrod", "city Kostinbrod", "гр. Костинброд", "гр.Костинброд", "Костинброд"} {
		require.Equal(t, "Костинброд", settlementName(name))
	}
	require.NotEqual(t, settlementName("гр. Костенец"), settlementName("с.Костенец"))
	require.Equal(t, settlementName("с. Гара Елин Пелин"), settlementName("village Gara Elin Pelin"))
	require.NotEqual(t, settlementName("Elin Pelin"), settlementName("Gara Elin Pelin"))
}

func TestOblastAskingSchedule(t *testing.T) {
	now := time.Date(2026, 12, 24, 9, 5, 0, 0, time.UTC)
	sources := []string{"address_oblast_sale", "imot_oblast_sale"}
	before := oblastAskingDue(now.Add(-time.Second), sources)
	require.Equal(t, "2026-12-24T02:05:00Z", before["address_oblast_sale"].Format(time.RFC3339))
	require.Equal(t, "2026-12-24T07:05:00Z", before["imot_oblast_sale"].Format(time.RFC3339))
	require.Equal(t, "2026-12-24T08:05:00Z", oblastAskingDue(now, sources)["address_oblast_sale"].Format(time.RFC3339))
}

func TestRegionCannotFallThroughToCity(t *testing.T) {
	for _, test := range []struct {
		sale  bool
		query string
	}{
		{false, "region=oblast&view=inventory"},
		{false, "region=oblast&view=summary"},
		{false, "region=oblast&view=watchlist"},
		{false, "region=oblast&view=analytics"},
		{false, "region=oblast&view=analytics-history"},
		{true, "region=oblast"},
		{true, "region=oblast&view=map"},
		{true, "region=oblast&view=comparables"},
		{true, "settlement=Svoge&view=inventory"},
		{true, "region=oblast&view=inventory&after_source=imot_sale"},
		{true, "region=oblast&view=inventory&source=address_sale"},
		{true, "region=oblast&view=inventory&district=Svoge&settlement=Samokov"},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/api/sale-offers?"+test.query, nil)
		require.True(t, readMarketView(w, r, nil, zap.NewNop(), test.sale, 0))
		require.Equal(t, http.StatusBadRequest, w.Code)
	}
}
