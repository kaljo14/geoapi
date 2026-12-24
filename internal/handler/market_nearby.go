package handler

import (
	"errors"
	"net/url"
	"strconv"

	"github.com/jackc/pgx/v5"
)

func sofiaSite(lng, lat float64) bool {
	return lat >= 42.55 && lat <= 42.85 && lng >= 23.15 && lng <= 23.6
}

// A user-selected point is independent of the portal location. Keep coordinates
// out of shared monitor links and never use this request to modify a listing.
func nearbyParams(q url.Values, sale bool) (pgx.NamedArgs, error) {
	lat, errLat := strconv.ParseFloat(q.Get("lat"), 64)
	lng, errLng := strconv.ParseFloat(q.Get("lng"), 64)
	if sale || len(q) != 3 || len(q["lat"]) != 1 || len(q["lng"]) != 1 || errLat != nil || errLng != nil ||
		!sofiaSite(lng, lat) {
		return nil, errors.New("invalid Sofia site")
	}
	return pgx.NamedArgs{"lat": lat, "lng": lng}, nil
}

// Both views use identical business membership, independent of filters or
// zoom. The initial envelope contains the full circle throughout Sofia. Check
// the unrounded spherical distance before limiting only the list of names.
const siteBusinesses = `, categories AS (
 SELECT * FROM (VALUES ('grocery store',1),('barbershop',2),('gym',3),('carwash',4)) v(category,sort_order)
), sample AS MATERIALIZED (
 SELECT p.category, p.place_id, p.name, p.scraped_at::timestamptz AS scraped_at, p.lat, p.lng,
        ST_SetSRID(ST_MakePoint(p.lng,p.lat),4326) AS point
 FROM places p JOIN categories c ON c.category=p.category
 WHERE p.business_status='OPERATIONAL' AND p.lat BETWEEN 42.54 AND 42.86 AND p.lng BETWEEN 23.14 AND 23.61
), candidates AS MATERIALIZED (
 SELECT s.idx,p.*,ST_DistanceSphere(p.point,s.pin) AS metres
 FROM sites s JOIN sample p ON p.point && ST_Expand(s.pin,0.01)
), ranked AS (
 SELECT *,row_number() OVER (PARTITION BY idx,category ORDER BY metres,place_id) AS rank
 FROM candidates WHERE metres<=500
), details AS (
 SELECT idx,category,count(*) AS nearby,
  jsonb_agg(jsonb_build_object('id',place_id,'name',name,'metres',round(metres::numeric),
     'lat',lat,'lng',lng,'seen',scraped_at) ORDER BY rank) FILTER(WHERE rank<=10) AS businesses
 FROM ranked GROUP BY idx,category
), coverage AS (
 SELECT category,count(*) AS records,min(scraped_at) AS oldest,max(scraped_at) AS latest FROM sample GROUP BY category
), businesses AS (
 SELECT s.idx,jsonb_agg(jsonb_build_object(
  'category',c.category,'records',coalesce(v.records,0),'latest',v.latest,'oldest',v.oldest,
  'count',CASE WHEN v.records>0 THEN coalesce(d.nearby,0) END,
  'source','places','method','operational_records','reason',CASE WHEN v.records IS NULL THEN 'no_data' END,
  'businesses',coalesce(d.businesses,'[]'::jsonb)) ORDER BY c.sort_order) AS categories
 FROM sites s CROSS JOIN categories c LEFT JOIN coverage v USING(category)
 LEFT JOIN details d USING(idx,category) GROUP BY s.idx
)`

const marketNearby = `WITH sites AS (
 SELECT 1 AS idx, ST_SetSRID(ST_MakePoint(@lng::float8,@lat::float8),4326) AS pin
)` + siteBusinesses + `
SELECT jsonb_build_object('radius',500,'categories',categories) FROM businesses`
