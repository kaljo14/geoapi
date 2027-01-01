package handler

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

// This endpoint has no viewport or pin requirement. Unlike general inventory,
// every record in a sample must be on the latest completed scan of its portal.
var askingKinds = []string{"Studio", "1-bedroom apartment", "2-bedroom apartment", "3-bedroom apartment", "Large apartment", "Houses", "Shop", "Office"}

func validAskingMap(params url.Values) bool {
	for k, v := range params {
		if len(v) != 1 || (k != "view" && k != "type" && k != "vat") {
			return false
		}
	}
	kind := params.Get("type")
	return params.Get("view") == "asking-map" && (kind == "" || slices.Contains(askingKinds, kind)) &&
		slices.Contains([]string{"included", "excluded", "unknown"}, params.Get("vat"))
}

// The longest completed local sales run took 40 minutes. Allow an hour after
// the scheduled start for publication. Sales jobs run in UTC, rentals use
// Sofia local time and never expect a weekend publication.
func askingDue(now time.Time, sale bool) (map[string]time.Time, error) {
	before := now.Add(-time.Hour)
	due := make(map[string]time.Time)
	if sale {
		for _, source := range []string{"address_sale", "bgproperties_sale", "home2u_sale", "imoti_sale", "imot_sale"} {
			offset := 20 * time.Minute
			if source == "imot_sale" {
				offset += 2 * time.Hour
			}
			due[source] = before.UTC().Add(-offset).Truncate(3 * time.Hour).Add(offset)
		}
		return due, nil
	}
	zone, err := time.LoadLocation("Europe/Sofia")
	if err != nil {
		return nil, err
	}
	for day := before.In(zone); ; day = day.AddDate(0, 0, -1) {
		if day.Weekday() == time.Sunday || day.Weekday() == time.Saturday {
			continue
		}
		for _, hour := range []int{15, 12, 9} {
			t := time.Date(day.Year(), day.Month(), day.Day(), hour, 0, 0, 0, zone)
			if t.After(before) {
				continue
			}
			for _, source := range []string{"address", "bgproperties", "home2u", "imot"} {
				due[source] = t.UTC()
			}
			return due, nil
		}
	}
}

// The first statement and the data read share a repeatable-read snapshot.
// Clock changes invalidate the cache at publication. Row revisions also
// cover grouping and location corrections between publications. The map
// always joins current boundaries client-side, with a fixed edition identifier.
const askingRevision = `WITH portals AS (
 SELECT id, split_part(id,'_',1) AS portal,
        s.last_successful_cursor AS observed,
        CASE WHEN NOT (@due::jsonb ? id) THEN 'unscheduled'
             WHEN s.last_successful_cursor IS NULL OR NOT EXISTS (
               SELECT FROM ingestion_runs r WHERE r.source=src.id AND r.observed_at=s.last_successful_cursor
                AND r.status='complete' AND r.mode='collect'
             ) THEN 'unavailable'
             WHEN s.last_successful_cursor < (@due::jsonb->>id)::timestamptz THEN 'overdue'
             ELSE 'current' END AS state
 FROM unnest(@sources::text[]) src(id) LEFT JOIN sources s ON s.source=src.id
)
SELECT coalesce(array_agg(id ORDER BY id) FILTER(WHERE state='current'),'{}'),
       jsonb_agg(jsonb_build_object('source',portal,'observed',observed,'state',state) ORDER BY portal),
       jsonb_build_array(
          (SELECT jsonb_build_array(sum(o.xmin::text::bigint),sum(b.revision))
           FROM offers o LEFT JOIN LATERAL (
             SELECT xmin::text::bigint AS revision FROM offer_observations
             WHERE id=o.current_observation OFFSET 0
           ) b ON true
           WHERE o.source=ANY(@sources) AND o.lifecycle='active'),
          (SELECT sum(xmin::text::bigint) FROM listing_location_reviews),
          (SELECT sum(xmin::text::bigint) FROM listing_location_releases),
          (SELECT sum(xmin::text::bigint) FROM listing_location_evidence),
          (SELECT sum(xmin::text::bigint) FROM cadastre_current))
 FROM portals`

// A city name alone is not a usable neighborhood. Unmatched but specific
// names stay in the results for list-only access.
const usableNeighborhood = `lower(neighborhood) NOT IN ('','-','unknown','sofia','софия','гр. софия','гр.софия')`

// A compact list of contributing ad IDs lets users inspect the exact
// denominator, including unpinned offers, without paginating the entire city.
const askingResult = `, priced AS MATERIALIZED (
 SELECT f.neighborhood, f.source, f.external_id, f.last_seen, f.location IS NULL AS unpinned, f.price_per_sqm AS rate
 FROM filtered f JOIN sources s USING(source)
 WHERE f.source=ANY(@ready) AND f.lifecycle='active' AND f.missing_count=0 AND f.last_seen=s.last_successful_cursor
   AND f.price_per_sqm>0 AND f.price_usd IS NULL AND f.area_sqm>0 AND ` + usableNeighborhood + `
), districts AS (
 SELECT neighborhood AS name, count(*) AS n, count(*) FILTER(WHERE unpinned) AS unpinned,
        min(last_seen) AS oldest, max(last_seen) AS latest,
        array_agg(DISTINCT split_part(source,'_',1)) AS portals,
        array_agg(split_part(source,'_',1)||':'||external_id ORDER BY source,external_id) AS members,
        CASE WHEN count(*)>=10 THEN round((percentile_cont(.25) WITHIN GROUP (ORDER BY rate))::numeric,2) END AS low,
        CASE WHEN count(*)>=10 THEN round((percentile_cont(.50) WITHIN GROUP (ORDER BY rate))::numeric,2) END AS median,
        CASE WHEN count(*)>=10 THEN round((percentile_cont(.75) WITHIN GROUP (ORDER BY rate))::numeric,2) END AS high
 FROM priced GROUP BY neighborhood
)
 SELECT coalesce(jsonb_agg(to_jsonb(d) ORDER BY n DESC, name),'[]'::jsonb) FROM districts d`

func askingQuery() string {
	// Look up each current observation by its primary key before filtering
	// JSON fields. A generic plan can otherwise scan each historical row.
	q := strings.Replace(marketBase, "/* rental archive */", " WHERE o.lifecycle='active' AND o.missing_count=0 AND "+askingTerms, 1)
	return strings.ReplaceAll(q, "JOIN offer_observations b ON b.id=o.current_observation", currentObservationLookup) + askingResult
}

// A client may remain open across a deployment. Include the query and
// reviewed aliases so a changed classification refreshes its previous map.
var askingCodeRevision = sha256.Sum256(fmt.Appendf(nil, "sofiaplan-297-2019/%s/%v/%x", askingQuery(), cityAliases, sha256.Sum256(pinPolicyJSON)))

// Keep one immutable result per cohort, bounded by the type and VAT allow lists.
// Sales and rentals have separate handler instances and therefore separate caches.
type askingMapCache struct {
	sync.Mutex
	entries map[string]askingSnapshot
}

type askingSnapshot struct {
	Version   string          `json:"version"`
	Portals   json.RawMessage `json:"portals"`
	Districts json.RawMessage `json:"districts"`
}

func (c *askingMapCache) load(ctx context.Context, pool *pgxpool.Pool, params url.Values, sale bool, now time.Time) (askingSnapshot, error) {
	var result askingSnapshot
	due, err := askingDue(now, sale)
	if err != nil {
		return result, err
	}
	args, err := marketParams(params, sale)
	if err != nil {
		return result, err
	}
	args["due"] = due
	key := fmt.Sprintf("%t/%s/%s", sale, params.Get("type"), params.Get("vat"))
	err = pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL jit=off; SET LOCAL statement_timeout='10s'; SET LOCAL max_parallel_workers_per_gather=0; SET LOCAL plan_cache_mode=force_custom_plan`); err != nil {
			return err
		}
		var ready []string
		var revisions []byte
		if err := tx.QueryRow(ctx, askingRevision, args).Scan(&ready, &result.Portals, &revisions); err != nil {
			return err
		}
		result.Version = fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%x/%s/%s/%s", askingCodeRevision, key, result.Portals, revisions)))
		c.Lock()
		cached := c.entries[key]
		c.Unlock()
		if cached.Version == result.Version {
			result.Districts = cached.Districts
			return nil
		}
		if len(ready) == 0 {
			result.Districts = json.RawMessage("[]")
			return nil
		}
		args["ready"] = ready
		if kind := params.Get("type"); kind == "" || slices.Contains(commercialPins.Categories, kind) {
			rejected, err := commercialPinIssues(ctx, tx, args)
			if err != nil {
				return err
			}
			args["pinIssues"] = rejected
		}
		return tx.QueryRow(ctx, askingQuery(), args).Scan(&result.Districts)
	})
	if err == nil {
		c.Lock()
		if c.entries == nil {
			c.entries = make(map[string]askingSnapshot)
		}
		c.entries[key] = result
		c.Unlock()
	}
	return result, err
}

func (c *askingMapCache) serve(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, logger *zap.Logger, sale bool) {
	params := r.URL.Query()
	if r.Method != http.MethodGet || !validAskingMap(params) {
		http.Error(w, "Invalid Sofia city property type or VAT treatment", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 11*time.Second)
	defer cancel()
	started := time.Now()
	result, err := c.load(ctx, pool, params, sale, started)
	if err != nil {
		logger.Warn("asking map read failed", zap.Error(err), zap.Duration("elapsed", time.Since(started)))
		http.Error(w, "Asking prices temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Market-View", "asking-map")
	if err := json.NewEncoder(w).Encode(result); err != nil {
		logger.Debug("asking map response canceled", zap.Error(err))
	}
}
