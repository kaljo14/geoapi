package main

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRegionalScopes(t *testing.T) {
	now := time.Now()
	town, price := "Самоков", "50000.00"
	for _, tc := range []struct {
		region, city portal
		kind, url    string
	}{
		{addressOblast, addressSale, "Парцел/Терен", "https://address.bg/samokov-offer123"},
		{homeOblast, homeSale, "Къща", "https://home2u.bg/en/property/house-123/"},
		{bgOblast, bgSale, "House", "https://www.bulgarianproperties.com/Houses_in_Bulgaria/AD123BG_House_for_sale_near_Sofia.html"},
		{imotiOblast, imotiSale, "Къща", "https://imoti.bg/продажби/къща/софия-област/самоков-123.htm"},
		{imotOblast, imotSale, "Къща", "https://www.imot.bg/obiava-1j170000000000123-prodava-kashta-oblast-sofiya-gr-samokov"},
	} {
		p := tc.region
		require.Equal(t, p, portals[p.key])
		require.NotEqual(t, tc.city.key, p.key)
		require.NotEqual(t, tc.city.search, p.search)
		require.Empty(t, p.cover("https://example.com/image.jpg"))
		o := observation{ID: 123, URL: tc.url, Kind: tc.kind, District: &town, Area: "100.00", Price: &price, Geo: "none", Transaction: "sale", Period: "total", Currency: "EUR", VAT: "unknown", Scraped: now}
		if p == imotOblast {
			o.ID = 170000000000123
		}
		require.True(t, o.valid(now, p), p.key)
		if p == imotOblast || p == imotiOblast || p == bgOblast {
			require.False(t, o.valid(now, tc.city))
		}
		o.Kind = "Офис"
		require.False(t, o.valid(now, p))
	}
}
