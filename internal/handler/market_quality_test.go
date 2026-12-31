package handler

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// The historical replay needs the compiled queries including the exact
// aliases used by the API. Never export any database rows or credentials.
func TestCommercialReplayExpressions(t *testing.T) {
	require.Contains(t, marketDetail(false), marketShopDuplicates)
	require.Contains(t, marketDetail(true), marketStreetDetail)
	require.Contains(t, marketStreetDetail, marketStreetClue)
	require.Contains(t, marketShopDuplicates, currentObservationLookup)
	if os.Getenv("GEOPULSE_EXPORT_COMMERCIAL_SQL") != "1" {
		return
	}
	// Input is local to the test process. Only return decisions by ordinal,
	// never raw coordinates or property labels.
	var decisions []string
	if path := os.Getenv("GEOPULSE_PIN_INPUT"); path != "" {
		var points []struct {
			District string
			Lng, Lat float64
			Raw      bool
		}
		input, err := os.ReadFile(path)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(input, &points))
		for _, p := range points {
			label := p.District
			if !p.Raw {
				label = cityName(label)
			}
			decisions = append(decisions, commercialPinReason(label, p.Lng, p.Lat))
		}
	}
	markets := map[string]any{}
	for _, name := range []string{"rent", "sale"} {
		args, err := marketParams(url.Values{"view": {"inventory"}}, name == "sale")
		require.NoError(t, err)
		markets[name] = args["sources"]
	}
	report, err := json.Marshal(map[string]any{
		"aliases": cityAliases, "observation": currentObservationLookup,
		"category": marketCategory, "duplicates": marketShopDuplicates,
		"street": marketStreetClue, "detail": marketStreetDetail,
		"base": marketBase, "candidates": commercialPinCandidates, "markets": markets,
		"commercial": commercialPins.Categories, "decisions": decisions,
	})
	require.NoError(t, err)
	fmt.Println("GEOPULSE_SQL", string(report))
}
