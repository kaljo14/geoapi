package handler

import (
	"errors"
	"math"
	"net/url"
	"strconv"

	"github.com/jackc/pgx/v5"
)

// A user-selected point is independent of the portal location. Keep coordinates
// out of shared monitor links and never use this request to modify a listing.
func nearbyParams(q url.Values, sale bool) (pgx.NamedArgs, error) {
	lat, errLat := strconv.ParseFloat(q.Get("lat"), 64)
	lng, errLng := strconv.ParseFloat(q.Get("lng"), 64)
	if sale || len(q) != 3 || len(q["lat"]) != 1 || len(q["lng"]) != 1 || errLat != nil || errLng != nil ||
		math.IsNaN(lat) || math.IsNaN(lng) || lat < 42.55 || lat > 42.85 || lng < 23.15 || lng > 23.6 {
		return nil, errors.New("invalid Sofia site")
	}
	return pgx.NamedArgs{"lat": lat, "lng": lng}, nil
}

// Counts cover the full category. Only the nearest ten names are returned.
// A missing usable category has a null count, distinct from a measured zero.
const marketNearby = `WITH categories AS (
 SELECT * FROM (VALUES ('grocery store',1),('barbershop',2),('gym',3),('carwash',4)) v(category,sort_order)
), sample AS MATERIALIZED (
 SELECT p.category, p.place_id, p.name, p.scraped_at, p.lat, p.lng,
  ST_DistanceSphere(ST_SetSRID(ST_MakePoint(p.lng,p.lat),4326),
                    ST_SetSRID(ST_MakePoint(@lng::float8,@lat::float8),4326)) AS metres
 FROM places p JOIN categories c ON c.category=p.category
 WHERE p.business_status='OPERATIONAL' AND p.lat BETWEEN 42.54 AND 42.86 AND p.lng BETWEEN 23.14 AND 23.61
), ranked AS (
 SELECT *,row_number() OVER (PARTITION BY category ORDER BY metres,place_id) AS rank
 FROM sample WHERE metres<=500
), details AS (
 SELECT category,count(*) AS nearby,
  jsonb_agg(jsonb_build_object('id',place_id,'name',name,'metres',round(metres::numeric),
     'lat',lat,'lng',lng,'seen',scraped_at) ORDER BY rank) FILTER(WHERE rank<=10) AS businesses
 FROM ranked GROUP BY category
), coverage AS (
 SELECT category,count(*) AS records,max(scraped_at) AS latest FROM sample GROUP BY category
)
SELECT jsonb_build_object('radius',500,'categories',jsonb_agg(jsonb_build_object(
 'category',c.category,'records',coalesce(v.records,0),'latest',v.latest,
 'count',CASE WHEN v.records>0 THEN coalesce(d.nearby,0) END,
 'businesses',coalesce(d.businesses,'[]'::jsonb)) ORDER BY c.sort_order))
FROM categories c LEFT JOIN coverage v USING(category) LEFT JOIN details d USING(category)`
