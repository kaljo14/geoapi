package handler

import _ "embed"

// Only projected on a single ad's detail request. The offline audit runs
// this same expression against the frozen inventory.
//
//go:embed market_street_clue.sql
var marketStreetClue string

// A conflict or failed identity check for this exact observation vetoes
// the URL too. Expiry of positive evidence must not revive a disputed road.
var marketStreetDetail = `CASE WHEN EXISTS(
 SELECT FROM listing_location_evidence e JOIN offers o
   ON (o.source,o.external_id,o.current_observation)=(e.source,e.external_id,e.observation_id)
 WHERE (e.source,e.external_id)=(p.source,p.external_id)
   AND (e.evidence->>'rule'='imot-property-v3' OR e.evidence ? 'road_check')
   AND e.evidence->>'category' IN ('conflict','unavailable')
) THEN NULL ELSE ` + marketStreetClue + ` END`
