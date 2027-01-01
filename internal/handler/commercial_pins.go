package handler

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"
)

// The frontend exports its exact buffered SofiaPlan 297 rings, district
// groups and transliteration rules. They reject suspect published points,
// never supply a replacement coordinate. See quality/README.md.
//
//go:embed commercial_pins.json
var pinPolicyJSON []byte

type pinVertex [2]float64

type commercialPinRules struct {
	Categories []string
	Latin      map[string]string
	Aliases    map[string]string
	Known      map[string][]int
	Ambiguous  []string
	Urban      []int
	Rings      [][][]pinVertex
}

var commercialPins = func() commercialPinRules {
	var rules commercialPinRules
	if err := json.Unmarshal(pinPolicyJSON, &rules); err != nil {
		panic(err)
	}
	return rules
}()

var (
	pinPrefix   = regexp.MustCompile(`^(ж\.?\s*к|кв)(?:\.\s*|\s+)`)
	pinVillage  = regexp.MustCompile(`^(село|village(?: of)?)\s+`)
	pinCity     = regexp.MustCompile(`^(град|city)\s+`)
	pinDivision = regexp.MustCompile(`[.\s-]+`)
)

func pinDistrictKey(label string) string {
	// ECMAScript \s includes non-breaking spaces commonly left in titles.
	// RE2 \s only covers ASCII. Collapse each separator before applying
	// the same prefix and digit rules as the browser.
	label = strings.Map(func(r rune) rune {
		if r == '\ufeff' || (unicode.IsSpace(r) && r != '\u0085') {
			return ' '
		}
		return r
	}, label)
	name := pinPrefix.ReplaceAllString(strings.ToLower(strings.Trim(label, " ")), "")
	name = pinVillage.ReplaceAllString(name, "s")
	name = pinCity.ReplaceAllString(name, "gr")
	var latin strings.Builder
	for _, letter := range name {
		if spelling, ok := commercialPins.Latin[string(letter)]; ok {
			latin.WriteString(spelling)
		} else {
			latin.WriteRune(letter)
		}
	}
	// Keep "1-2" distinct from "12". Match districtKey in the browser.
	name = latin.String()
	var key strings.Builder
	last := 0
	digit := func(c byte) bool { return '0' <= c && c <= '9' }
	for _, sep := range pinDivision.FindAllStringIndex(name, -1) {
		key.WriteString(name[last:sep[0]])
		if sep[0] > 0 && sep[1] < len(name) && digit(name[sep[0]-1]) && digit(name[sep[1]]) {
			key.WriteByte('_')
		}
		last = sep[1]
	}
	key.WriteString(name[last:])
	name = key.String()
	for _, prefix := range [][2]string{{"village", "s"}, {"city", "gr"}} {
		if tail, ok := strings.CutPrefix(name, prefix[0]); ok && len(tail) > 0 && tail[0] >= 'a' && tail[0] <= 'z' {
			name = prefix[1] + tail
		}
	}
	if tail, ok := strings.CutPrefix(name, "zoneb"); ok && len(tail) > 0 && digit(tail[0]) {
		name = "zonab" + tail
	}
	if display, ok := commercialPins.Aliases[name]; ok {
		return display
	}
	return name
}

// Same half-open ray crossing as districts.ts, including hole boundaries.
func pinInside(point pinVertex, ring []pinVertex) bool {
	inside := false
	for i, j := 0, len(ring)-1; i < len(ring); i++ {
		a, b := ring[i], ring[j]
		if (a[1] > point[1]) != (b[1] > point[1]) &&
			point[0] < (b[0]-a[0])*(point[1]-a[1])/(b[1]-a[1])+a[0] {
			inside = !inside
		}
		j = i
	}
	return inside
}

func inPinGroup(point pinVertex, group []int) bool {
	for _, i := range group {
		rings := commercialPins.Rings[i]
		if pinInside(point, rings[0]) && !slices.ContainsFunc(rings[1:], func(hole []pinVertex) bool {
			return pinInside(point, hole)
		}) {
			return true
		}
	}
	return false
}

func commercialPinReason(district string, lng, lat float64) string {
	if math.IsNaN(lng) || math.IsNaN(lat) || math.IsInf(lng, 0) || math.IsInf(lat, 0) {
		return "Invalid portal coordinates"
	}
	point := pinVertex{lng, lat}
	id := pinDistrictKey(district)
	if group, ok := commercialPins.Known[id]; ok {
		if !inPinGroup(point, group) {
			return "Outside the advertised neighborhood"
		}
		if !slices.Contains(commercialPins.Ambiguous, id) {
			return ""
		}
	}
	if math.Hypot((lat-42.693)*111, (lng-23.322)*82) > 11 || !inPinGroup(point, commercialPins.Urban) {
		return "Outside Sofia’s urban coverage"
	}
	return ""
}

// Keep the raw ranking unchanged. Apply this projection to the results
// of that ranking and to both the paged and bulk client paths.
const screenedLocations = `SELECT o.source,o.external_id,o.lifecycle,o.first_seen,o.last_seen,o.missing_count,o.property_group,
        o.current_observation,o.location_rule,
        CASE WHEN o.location IS NOT NULL AND @pinIssues::jsonb ? (o.source||':'||o.external_id)
             THEN NULL ELSE o.location END AS location
 FROM located_offers o`

// Check every point used for a listing card including any approved
// replacement from migration 61, just like the browser. The main
// query runs in the same repeatable-read transaction. Filter before
// pagination, saved searches and clustering, keeping the original pin
// in the observation ledger and exposing the reason on its detail card.
const commercialPinCandidates = `
 SELECT o.source||':'||o.external_id,
        coalesce(@aliases::jsonb->>lower(trim(b.district)),trim(b.district),''),
        ST_X(o.location),ST_Y(o.location)
 FROM (
     -- Migration 61 allows a reviewed point only where the raw one is
     -- null. Separating the disjoint branches lets PostgreSQL use the
     -- portal spatial index and start the second branch from approvals.
     SELECT source,external_id,current_observation,location FROM offers
      WHERE source=ANY(@sources) AND location IS NOT NULL
     UNION ALL
     SELECT source,external_id,current_observation,location FROM located_offers
      WHERE source=ANY(@sources) AND location_rule IS NOT NULL AND location IS NOT NULL
 ) o
 JOIN LATERAL (
     SELECT fields->>'property_type' AS property_type, fields->>'neighborhood' AS district
     FROM offer_observations WHERE id=o.current_observation OFFSET 0
 ) b ON true
 WHERE (` + marketCategory + `)=ANY(@commercialTypes::text[])`

func commercialPinIssues(ctx context.Context, tx pgx.Tx, args pgx.NamedArgs) (map[string]string, error) {
	rows, err := tx.Query(ctx, commercialPinCandidates, pgx.NamedArgs{
		"sources": args["sources"], "aliases": args["aliases"], "commercialTypes": commercialPins.Categories,
	})
	if err != nil {
		return nil, fmt.Errorf("commercial pin check: %w", err)
	}
	defer rows.Close()
	rejected := make(map[string]string)
	for rows.Next() {
		var id, label string
		var lng, lat *float64
		if err := rows.Scan(&id, &label, &lng, &lat); err != nil {
			return nil, err
		}
		if lng == nil || lat == nil {
			rejected[id] = "Invalid portal coordinates"
			continue
		}
		if reason := commercialPinReason(label, *lng, *lat); reason != "" {
			rejected[id] = reason
		}
	}
	return rejected, rows.Err()
}
