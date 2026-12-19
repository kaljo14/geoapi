package handler

import (
	"net/http"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

// Return the active set and its source clock in one snapshot, including unplaced offers.
func RentalOffers(pool *pgxpool.Pool, logger *zap.Logger, addressOnly bool) http.HandlerFunc {
	return listingOffers(pool, logger, addressOnly, false)
}

func SaleOffers(pool *pgxpool.Pool, logger *zap.Logger) http.HandlerFunc {
	return listingOffers(pool, logger, false, true)
}

func listingOffers(pool *pgxpool.Pool, logger *zap.Logger, addressOnly, sale bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body []byte
		join := ""
		extra := ""
		history := "rental_history"
		activity := ""
		if !addressOnly && r.URL.Query().Get("activity") == "1" {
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
                WHERE b.source=ANY($2) AND run.status='complete' AND run.mode='collect'
            ),'[]'::json),`
		}
		status := `'scan_status',(SELECT json_object_agg(split_part(source,'_',1),status)
                       FROM (SELECT DISTINCT ON (source) source,status FROM ingestion_runs
                             WHERE source=ANY($2) ORDER BY source,started_at DESC) latest),`

		sources := []string{"address", "bgproperties", "home2u"}
		if sale {
			// Do not turn a map pin correction into a second asking price.
			history = `(SELECT source, offer_id, observed_at, price_eur, area_sqm, area_max_sqm, price_from, vat, url, price_per_sqm, baseline
              FROM (SELECT *, lag(ROW(price_eur,area_sqm,area_max_sqm,price_from,vat,url))
                    OVER (PARTITION BY source,offer_id ORDER BY observed_at) AS previous
                    FROM sale_history) samples
              WHERE ROW(price_eur,area_sqm,area_max_sqm,price_from,vat,url) IS DISTINCT FROM previous)`
			sources = []string{"address_sale", "bgproperties_sale", "home2u_sale"}
		}
		if !sale && !addressOnly && os.Getenv("CADASTRE_ENABLED") == "1" && r.URL.Query().Get("cadastre") == "1" {
			join = " LEFT JOIN rental_map rm ON rm.source=i.source AND rm.external_id=i.offer_id::text AND i.lifecycle='active' "
			extra = " || jsonb_build_object('resolution',rm.resolution)"
		}
		err := pool.QueryRow(r.Context(), `
 WITH inventory AS (
    SELECT o.source,(b.fields->>'area_max_sqm')::numeric AS area_max_sqm,
           coalesce((b.fields->>'price_from')::boolean,false) AS price_from,b.fields->>'vat' AS vat,
           o.external_id::bigint AS offer_id, b.canonical_url AS url, b.fields->>'image_url' AS image_url,
           b.fields->>'property_type' AS property_type, b.fields->>'neighborhood' AS neighborhood,
           nullif(b.fields->>'area_sqm','')::numeric AS area_sqm, (b.fields->>'price_eur')::numeric AS price_eur,
           (b.fields->>'floor')::int AS floor, ST_Y(o.location) AS lat, ST_X(o.location) AS lng,
           b.geo_source, o.last_seen AS scraped_at, o.missing_count, o.lifecycle
    FROM offers o JOIN offer_observations b ON b.id=o.current_observation
    WHERE o.source=ANY($2) AND (NOT $1 OR o.source='address')
    UNION ALL
    SELECT a.source,NULL,false,'unknown',a.offer_id, a.url, NULL::text, a.property_type, a.neighborhood, a.area_sqm, a.price_eur,
           a.floor, NULL, NULL, NULL, a.scraped_at, 0, 'historical'
    FROM rental_baselines a
    WHERE a.source=ANY($2) AND (NOT $1 OR a.source='address') AND NOT EXISTS (SELECT 1 FROM offers o WHERE o.source=a.source AND o.external_id=a.offer_id::text)
 ), history AS (
    SELECT h.source,h.offer_id, jsonb_agg(to_jsonb(h)-'offer_id'-'source' ORDER BY observed_at DESC, baseline) AS points
    FROM `+history+` h GROUP BY h.source,h.offer_id
 ), cards AS (
    SELECT i.*, to_jsonb(i) || jsonb_build_object('source',split_part(i.source,'_',1),
        'price_per_sqm',CASE WHEN NOT i.price_from AND i.area_max_sqm IS NULL THEN round(i.price_eur/nullif(i.area_sqm,0),2) END,
        'history',coalesce(h.points,'[]'::jsonb)) `+extra+` AS card
    FROM inventory i LEFT JOIN history h USING(source,offer_id) `+join+`
 )
 SELECT json_build_object(
    `+activity+status+`
    'observed_at',(SELECT max(last_successful_cursor) FROM sources WHERE source=ANY($2) AND (NOT $1 OR source='address')),
    'clocks',(SELECT json_object_agg(split_part(source,'_',1),last_successful_cursor) FROM sources WHERE source=ANY($2) AND (NOT $1 OR source='address')),
    'offers',coalesce(jsonb_agg(card ORDER BY neighborhood,offer_id)
        FILTER (WHERE lifecycle='active'),'[]'::jsonb),
    'archive',coalesce(jsonb_agg(card ORDER BY scraped_at DESC,offer_id)
        FILTER (WHERE lifecycle<>'active'),'[]'::jsonb)
 ) FROM cards`, addressOnly, sources).Scan(&body)
		if err != nil {
			logger.Error("read local listings", zap.Error(err))
			http.Error(w, "Listings unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(body)
	}
}
