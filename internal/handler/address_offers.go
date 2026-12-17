package handler

import (
	"net/http"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

// Return the active set and its source clock in one snapshot, including unplaced offers.
func RentalOffers(pool *pgxpool.Pool, logger *zap.Logger, addressOnly bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body []byte
		join := ""
		extra := ""
		if !addressOnly && os.Getenv("CADASTRE_ENABLED") == "1" && r.URL.Query().Get("cadastre") == "1" {
			join = " LEFT JOIN rental_map rm ON rm.source=i.source AND rm.external_id=i.offer_id::text AND i.lifecycle='active' "
			extra = " || jsonb_build_object('resolution',rm.resolution)"
		}
		err := pool.QueryRow(r.Context(), `
 WITH inventory AS (
    SELECT o.source,(b.fields->>'area_max_sqm')::numeric AS area_max_sqm,
           coalesce((b.fields->>'price_from')::boolean,false) AS price_from,b.fields->>'vat' AS vat,
           o.external_id::bigint AS offer_id, b.canonical_url AS url,
           b.fields->>'property_type' AS property_type, b.fields->>'neighborhood' AS neighborhood,
           (b.fields->>'area_sqm')::numeric AS area_sqm, (b.fields->>'price_eur')::numeric AS price_eur,
           (b.fields->>'floor')::int AS floor, ST_Y(o.location) AS lat, ST_X(o.location) AS lng,
           b.geo_source, o.last_seen AS scraped_at, o.missing_count, o.lifecycle
    FROM offers o JOIN offer_observations b ON b.id=o.current_observation
    WHERE (NOT $1 OR o.source='address')
    UNION ALL
    SELECT a.source,NULL,false,'unknown',a.offer_id, a.url, a.property_type, a.neighborhood, a.area_sqm, a.price_eur,
           a.floor, NULL, NULL, NULL, a.scraped_at, 0, 'historical'
    FROM rental_baselines a
    WHERE (NOT $1 OR a.source='address') AND NOT EXISTS (SELECT 1 FROM offers o WHERE o.source=a.source AND o.external_id=a.offer_id::text)
 ), history AS (
    SELECT h.source,h.offer_id, jsonb_agg(to_jsonb(h)-'offer_id'-'source' ORDER BY observed_at DESC, baseline) AS points
    FROM rental_history h GROUP BY h.source,h.offer_id
 ), cards AS (
    SELECT i.*, to_jsonb(i) || jsonb_build_object(
        'price_per_sqm',CASE WHEN NOT i.price_from AND i.area_max_sqm IS NULL THEN round(i.price_eur/nullif(i.area_sqm,0),2) END,
        'history',coalesce(h.points,'[]'::jsonb)) `+extra+` AS card
    FROM inventory i LEFT JOIN history h USING(source,offer_id) `+join+`
 )
 SELECT json_build_object(
    'observed_at',(SELECT max(last_successful_cursor) FROM sources WHERE NOT $1 OR source='address'),
    'clocks',(SELECT json_object_agg(source,last_successful_cursor) FROM sources WHERE NOT $1 OR source='address'),
    'offers',coalesce(jsonb_agg(card ORDER BY neighborhood,offer_id)
        FILTER (WHERE lifecycle='active'),'[]'::jsonb),
    'archive',coalesce(jsonb_agg(card ORDER BY scraped_at DESC,offer_id)
        FILTER (WHERE lifecycle<>'active'),'[]'::jsonb)
 ) FROM cards`, addressOnly).Scan(&body)
		if err != nil {
			logger.Error("read local rental offers", zap.Error(err))
			http.Error(w, "Listings unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(body)
	}
}
