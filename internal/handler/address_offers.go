package handler

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

// All listings reads share a small budget so they cannot occupy the API's
// entire connection pool or queue indefinitely behind another listings query.
var listingsSlots = make(chan struct{}, 2)

// Allow only a small, short queue for simultaneous page opens.
var listingsWaiting = make(chan struct{}, 4)

// Return the active set and its source clock in one snapshot, including unplaced offers.
func RentalOffers(pool *pgxpool.Pool, logger *zap.Logger, addressOnly bool) http.HandlerFunc {
	return listingOffers(pool, logger, addressOnly, false)
}

func SaleOffers(pool *pgxpool.Pool, logger *zap.Logger) http.HandlerFunc {
	return listingOffers(pool, logger, false, true)
}

func listingOffers(pool *pgxpool.Pool, logger *zap.Logger, addressOnly, sale bool) http.HandlerFunc {
	var askingMap askingMapCache
	return func(w http.ResponseWriter, r *http.Request) {
		if !addressOnly && r.Method == http.MethodGet && r.URL.Query().Get("view") == "photos" {
			listingPhotos(w, r, pool, sale)
			return
		}
		select {
		case listingsWaiting <- struct{}{}:
		default:
			w.Header().Set("Retry-After", "2")
			http.Error(w, "Listings busy", http.StatusServiceUnavailable)
			return
		}
		wait := time.NewTimer(500 * time.Millisecond)
		defer wait.Stop()
		queuedAt := time.Now()
		select {
		case listingsSlots <- struct{}{}:
			<-listingsWaiting
			defer func() { <-listingsSlots }()
		case <-wait.C:
			<-listingsWaiting
			w.Header().Set("Retry-After", "2")
			http.Error(w, "Listings busy", http.StatusServiceUnavailable)
			return
		case <-r.Context().Done():
			<-listingsWaiting
			return
		}
		queueWait := time.Since(queuedAt)

		if !addressOnly && r.URL.Query().Get("view") == "asking-map" {
			askingMap.serve(w, r, pool, logger, sale)
			return
		}
		if !addressOnly && readMarketView(w, r, pool, logger, sale, queueWait) {
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		r = r.WithContext(ctx)
		if r.Method != http.MethodGet {
			http.Error(w, "Unknown market view", http.StatusBadRequest)
			return
		}
		var body []byte
		query := r.URL.Query()
		withActivity := query.Get("activity") == "1"
		var view string
		if sale && !withActivity {
			switch query.Get("view") {
			case "map":
				view = "map"
			case "unplaced":
				view = "unplaced"
			}
		}
		join := ""
		extra := ""
		history := "rental_history"
		activity := ""
		if !addressOnly && withActivity {
			// A withdrawal references the last observation, but happened on a later scan.
			activity = `'scans',coalesce((
                SELECT json_agg(json_build_object(
                    'source',split_part(source,'_',1),'at',coalesce(observed_at,started_at),
                    'status',status,'total',counts->'total','unplaced',counts->'unplaced'
                ) ORDER BY coalesce(observed_at,started_at) DESC)
                FROM ingestion_runs WHERE source=ANY($2) AND mode='collect'
            ),'[]'::json),
            'events',coalesce((
                SELECT json_agg(json_build_object(
                    'id',e.id::text, 'source',split_part(b.source,'_',1),
                    'offer_id',b.external_id::bigint,'at',run.observed_at,
                    'kind',e.transition,'before',e.old_values,'after',e.new_values
                ) ORDER BY run.observed_at DESC, e.id DESC)
                FROM offer_events e JOIN ingestion_runs run ON run.id=e.run_id
                JOIN offer_observations b ON b.id=e.observation_id
                WHERE b.source=ANY($2) AND NOT EXISTS (SELECT FROM grouped g WHERE g.source=b.source AND g.external_id=b.external_id AND g.rank>1)
                  AND run.status='complete' AND run.mode='collect'
            ),'[]'::json),`
		}
		status := `'scan_status',(SELECT json_object_agg(split_part(source,'_',1),status)
                       FROM (SELECT DISTINCT ON (source) source,status FROM ingestion_runs
                             WHERE source=ANY($2) ORDER BY source,started_at DESC) latest),`

		sources := []string{"address", "bgproperties", "home2u", "imoti", "imot"}
		if sale {
			// Do not turn a map pin correction into a second asking price.
			history = `(SELECT source, offer_id, observed_at, price_eur, area_sqm, area_max_sqm, price_from, vat, url, price_per_sqm, baseline
              FROM (SELECT *, lag(ROW(price_eur,area_sqm,area_max_sqm,price_from,vat,url))
                    OVER (PARTITION BY source,offer_id ORDER BY observed_at) AS previous
                    FROM sale_history) samples
              WHERE ROW(price_eur,area_sqm,area_max_sqm,price_from,vat,url) IS DISTINCT FROM previous)`
			sources = []string{"address_sale", "bgproperties_sale", "home2u_sale", "imoti_sale", "imot_sale"}
		}
		if !sale && !addressOnly && os.Getenv("CADASTRE_ENABLED") == "1" && query.Get("cadastre") == "1" {
			join = " LEFT JOIN rental_map rm ON rm.source=i.source AND rm.external_id=i.offer_id::text AND i.lifecycle='active' "
			extra = " || jsonb_build_object('resolution'," + strings.ReplaceAll(reviewedRentalResolution, "@pinIssues", "$3") + ")"
		}
		inventoryTail := `    UNION ALL
    SELECT a.source,NULL,false,'unknown',a.offer_id, a.url,NULL::text,NULL::jsonb,NULL::jsonb, NULL::numeric, a.property_type, a.neighborhood, a.area_sqm, a.price_eur,
           a.floor, NULL, NULL, NULL, NULL::timestamptz, a.scraped_at, 0, 'historical',NULL::jsonb
    FROM rental_baselines a
    WHERE a.source=ANY($2) AND (NOT $1 OR a.source='address') AND NOT EXISTS (SELECT 1 FROM offers o WHERE o.source=a.source AND o.external_id=a.offer_id::text)`
		historyCTEs := `, imot_prices AS (
    -- Imot.bg publishes some USD asks. Keep currency changes in the timeline.
    SELECT b.source,b.external_id::bigint AS offer_id,b.observed_at,
           (b.fields->>'price_eur')::numeric AS price_eur,(b.fields->>'price_usd')::numeric AS price_usd,
           nullif(b.fields->>'area_sqm','')::numeric AS area_sqm,b.canonical_url AS url,b.fields->>'vat' AS vat
    FROM offer_events e JOIN offer_observations b ON b.id=e.observation_id
    WHERE b.source=ANY($2) AND b.source IN ('imot','imot_sale')
      AND e.transition IN ('new','price_changed','terms_changed','relisted')
    GROUP BY b.id
 ), history AS (
    SELECT h.source,h.offer_id, jsonb_agg(to_jsonb(h)-'offer_id'-'source' ORDER BY observed_at DESC, baseline) AS points
    FROM ` + history + ` h WHERE h.source NOT IN ('imot','imot_sale') GROUP BY h.source,h.offer_id
    UNION ALL
    SELECT source,offer_id,jsonb_agg((to_jsonb(p)-'offer_id'-'source') || jsonb_build_object(
        'price_per_sqm',round(price_eur/nullif(area_sqm,0),2),'baseline',false,'price_from',false)
        ORDER BY observed_at DESC) FROM imot_prices p GROUP BY source,offer_id
 )`
		historyJoin := " LEFT JOIN history h USING(source,offer_id) "
		historyPoints := "coalesce(h.points,'[]'::jsonb)"
		result := `'offers',coalesce(jsonb_agg(card ORDER BY neighborhood,offer_id)
        FILTER (WHERE lifecycle='active'),'[]'::jsonb),
    'archive',coalesce(jsonb_agg(card ORDER BY scraped_at DESC,offer_id)
        FILTER (WHERE lifecycle<>'active'),'[]'::jsonb)`
		if view != "" {
			// These projections return active listings without price events.
			inventoryTail = "    AND o.lifecycle='active'"
			historyCTEs = ""
			historyJoin = ""
			historyPoints = "'[]'::jsonb"
			result = `'offers',coalesce(json_agg(card),'[]'::json),'archive','[]'::json`
			if view == "map" {
				inventoryTail += " AND o.location IS NOT NULL"
				// Count the unplaced group winners without joining observations.
				result += `,
    'unplaced', (SELECT count(*) FROM screened o
        WHERE o.source=ANY($2) AND o.lifecycle='active' AND o.location IS NULL
          AND NOT EXISTS (SELECT FROM grouped g
              WHERE g.source=o.source AND g.external_id=o.external_id AND g.rank>1))`
			} else {
				inventoryTail += " AND o.location IS NULL"
			}
		}
		err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
			// Parallel joins on the citywide inventory can exceed Docker's
			// shared memory limit. Keep the setting local to this snapshot.
			if _, err := tx.Exec(ctx, "SELECT set_config('max_parallel_workers_per_gather','0',true), set_config('statement_timeout','4500',true), set_config('jit','off',true)"); err != nil {
				return err
			}
			rejected, err := commercialPinIssues(ctx, tx, pgx.NamedArgs{"sources": sources, "aliases": cityAliases})
			if err != nil {
				return err
			}
			return tx.QueryRow(ctx, `
 WITH grouped AS (
    -- Only reviewed identities share a property_group. Keep the best active
    -- listing and expose the other links without combining price histories.
    SELECT o.source,o.external_id,o.property_group,b.canonical_url,
           row_number() OVER (PARTITION BY o.property_group ORDER BY
               o.missing_count, o.location IS NULL, b.fields->>'price_eur' IS NULL,
               o.source,o.external_id) AS rank
    FROM located_offers o JOIN offer_observations b ON b.id=o.current_observation
    WHERE o.property_group IS NOT NULL AND o.lifecycle='active'
      AND o.source=ANY($2) AND (NOT $1 OR o.source='address')
 ), screened AS NOT MATERIALIZED (
    `+strings.ReplaceAll(screenedLocations, "@pinIssues", "$3")+`
 ), inventory AS (
    SELECT o.source,(b.fields->>'area_max_sqm')::numeric AS area_max_sqm,
           coalesce((b.fields->>'price_from')::boolean,false) AS price_from,b.fields->>'vat' AS vat,
           o.external_id::bigint AS offer_id, b.canonical_url AS url, b.fields->>'image_url' AS image_url, coalesce(CASE WHEN o.lifecycle='active' THEN `+galleryPreview+` ELSE `+galleryURLs+` END,b.fields->'image_urls') AS image_urls, b.fields->'reposts' AS reposts, (b.fields->>'price_usd')::numeric AS price_usd,
           b.fields->>'property_type' AS property_type, b.fields->>'neighborhood' AS neighborhood,
           nullif(b.fields->>'area_sqm','')::numeric AS area_sqm, (b.fields->>'price_eur')::numeric AS price_eur,
           (b.fields->>'floor')::int AS floor, ST_Y(o.location) AS lat, ST_X(o.location) AS lng,
           coalesce(o.location_rule,b.geo_source) AS geo_source, o.first_seen, o.last_seen AS scraped_at, o.missing_count, o.lifecycle,
           (SELECT jsonb_agg(jsonb_build_object('source',split_part(alt.source,'_',1),
                     'url',alt.canonical_url,'offer_id',alt.external_id::bigint) ORDER BY alt.rank)
            FROM grouped alt WHERE alt.property_group=o.property_group AND alt.rank>1
              AND o.lifecycle='active') AS other_listings
    FROM screened o JOIN offer_observations b ON b.id=o.current_observation
    LEFT JOIN offer_galleries g ON g.source=o.source AND g.external_id=o.external_id AND g.canonical_url=b.canonical_url
    WHERE o.source=ANY($2) AND (NOT $1 OR o.source='address')
    AND NOT EXISTS (SELECT FROM grouped g WHERE g.source=o.source AND g.external_id=o.external_id AND g.rank>1)
`+inventoryTail+`
 )`+historyCTEs+`, cards AS (
    SELECT i.*, to_jsonb(i) ||
        CASE WHEN i.lifecycle<>'historical' AND $3::jsonb ? (i.source||':'||i.offer_id)
             THEN jsonb_build_object('hiddenPin',$3::jsonb->>(i.source||':'||i.offer_id))
             ELSE '{}'::jsonb END ||
        jsonb_build_object('source',split_part(i.source,'_',1),
        'price_per_sqm',CASE WHEN NOT i.price_from AND i.area_max_sqm IS NULL THEN round(i.price_eur/nullif(i.area_sqm,0),2) END,
        'history',`+historyPoints+`) `+extra+` AS card
    FROM inventory i`+historyJoin+join+`
 )
 SELECT json_build_object(
    `+activity+status+`
    'observed_at',(SELECT max(last_successful_cursor) FROM sources WHERE source=ANY($2) AND (NOT $1 OR source='address')),
    'clocks',(SELECT json_object_agg(split_part(source,'_',1),last_successful_cursor) FROM sources WHERE source=ANY($2) AND (NOT $1 OR source='address')),
    `+result+`
 ) FROM cards`, addressOnly, sources, rejected).Scan(&body)
		})
		if err != nil {
			logger.Error("read local listings", zap.Error(err))
			http.Error(w, "Listings unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if view != "" {
			w.Header().Set("X-Sale-Offers-View", view)
		}
		if _, err := w.Write(body); err != nil {
			logger.Warn("write listings", zap.Error(err))
		}
	}
}
