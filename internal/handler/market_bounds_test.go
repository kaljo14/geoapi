package handler

import (
	"net/url"
	"testing"
)

func TestAnalyticsPropertyBounds(t *testing.T) {
	for _, view := range []string{"analytics", "analytics-history", "inventory", "activity", "watchlist"} {
		q := url.Values{
			"view": {view}, "min_price": {"500"}, "max_area": {"80"}, "min_rate": {"9.5"}, "vat": {"excluded"},
		}
		args, err := marketParams(q, false)
		if err != nil || args["vat"] != "excluded" {
			t.Fatalf("%s: %v", view, err)
		}
		for key, expected := range map[string]float64{"min_price": 500, "max_area": 80, "min_rate": 9.5} {
			value, ok := args[key].(*float64)
			if !ok || value == nil || *value != expected {
				t.Errorf("%s: incorrect %s", view, key)
			}
		}
	}
	for key, value := range map[string]string{"min_price": "NaN", "max_area": "-1", "min_rate": "Inf", "vat": "any"} {
		if _, err := marketParams(url.Values{key: {value}}, true); err == nil {
			t.Errorf("accepted invalid %s", key)
		}
	}
}
