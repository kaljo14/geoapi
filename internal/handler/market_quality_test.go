package handler

import (
	"encoding/json"
	"fmt"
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
	report, err := json.Marshal(map[string]any{
		"aliases": cityAliases, "observation": currentObservationLookup,
		"category": marketCategory, "duplicates": marketShopDuplicates,
		"street": marketStreetClue, "detail": marketStreetDetail,
	})
	require.NoError(t, err)
	fmt.Println("GEOPULSE_SQL", string(report))
}
