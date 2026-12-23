package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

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

func TestRegionCannotFallThroughToCity(t *testing.T) {
	for _, test := range []struct {
		sale  bool
		query string
	}{
		{false, "region=oblast&view=inventory"},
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
