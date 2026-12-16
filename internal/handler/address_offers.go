package handler

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

// Return the active set and its source clock in one snapshot, including unplaced offers.
func AddressOffers(pool *pgxpool.Pool, logger *zap.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body []byte
		err := pool.QueryRow(r.Context(), `
 WITH inventory AS (
    SELECT o.external_id::bigint AS offer_id, b.canonical_url AS url,
           b.fields->>'property_type' AS property_type, b.fields->>'neighborhood' AS neighborhood,
           (b.fields->>'area_sqm')::numeric AS area_sqm, (b.fields->>'price_eur')::numeric AS price_eur,
           (b.fields->>'floor')::int AS floor, ST_Y(o.location) AS lat, ST_X(o.location) AS lng,
           b.geo_source, o.last_seen AS scraped_at, o.missing_count, o.lifecycle
    FROM offers o JOIN offer_observations b ON b.id=o.current_observation
    WHERE o.source='address'
    UNION ALL
    SELECT a.offer_id, a.url, a.property_type, a.neighborhood, a.area_sqm, a.price_eur,
           a.floor, NULL, NULL, NULL, a.scraped_at, 0, 'historical'
    FROM address_baseline a
    WHERE NOT EXISTS (SELECT 1 FROM offers o WHERE o.source='address' AND o.external_id=a.offer_id::text)
 ), history AS (
    SELECT h.offer_id, jsonb_agg(to_jsonb(h)-'offer_id' ORDER BY observed_at DESC, baseline) AS points
    FROM address_rent_history h GROUP BY h.offer_id
 ), cards AS (
    SELECT i.*, to_jsonb(i) || jsonb_build_object(
        'price_per_sqm',round(i.price_eur/nullif(i.area_sqm,0),2),
        'history',coalesce(h.points,'[]'::jsonb)) AS card
    FROM inventory i LEFT JOIN history h USING(offer_id)
 )
 SELECT json_build_object(
    'observed_at',(SELECT last_successful_cursor FROM sources WHERE source='address'),
    'offers',coalesce(jsonb_agg(card ORDER BY neighborhood,offer_id)
        FILTER (WHERE lifecycle='active'),'[]'::jsonb),
    'archive',coalesce(jsonb_agg(card ORDER BY scraped_at DESC,offer_id)
        FILTER (WHERE lifecycle<>'active'),'[]'::jsonb)
 ) FROM cards`).Scan(&body)
		if err != nil {
			logger.Error("read local address offers", zap.Error(err))
			http.Error(w, "Listings unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(body)
	}
}
