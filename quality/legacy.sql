-- Earlier tables use a different collector. Do not copy their address text
-- or broker descriptions to disk, reconstruct a missing prefix or geocode.
BEGIN TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL TIME ZONE 'UTC';
WITH archived AS (
  SELECT 'address' AS portal, a.offer_id::text AS id, a.url, a.property_type, a.neighborhood,
    a.area_sqm,a.price_eur,a.floor,a.geo_source,a.location,a.scraped_at::date AS checked,
    a.address_text, NULL::text AS description, b.offer_id IS NOT NULL AS in_baseline
  FROM adres_locations a LEFT JOIN address_baseline b USING (offer_id)
  UNION ALL
  SELECT 'bgproperties', a.property_id::text, a.url, a.property_type, a.neighborhood,
    a.area_sqm,a.price_eur,a.floor,a.geo_source,a.location,a.scraped_at::date,
    NULL, a.description, b.offer_id IS NOT NULL
  FROM bgproperties_locations a LEFT JOIN bgproperties_baseline b ON b.offer_id=a.property_id
), compared AS (
  SELECT a.*,o.external_id IS NOT NULL AS active, o.location AS latest_pin,
    (x.fields->>'floor')::integer AS current_floor,
    a.area_sqm=(x.fields->>'area_sqm')::numeric AND a.price_eur=(x.fields->>'price_eur')::numeric AS terms,
    (a.url,a.property_type,a.neighborhood)=(x.canonical_url,x.fields->>'property_type',x.fields->>'neighborhood')
      AND o.missing_count=0 AND x.fields->>'transaction'='rent' AND x.fields->>'currency'='EUR'
      AND x.fields->>'period'='month' AND x.fields->>'area_max_sqm' IS NULL
      AND NOT coalesce((x.fields->>'price_from')::boolean,false) AS same_ad
  FROM archived a LEFT JOIN offers o ON o.lifecycle='active' AND (o.source,o.external_id)=(a.portal,a.id)
  LEFT JOIN offer_observations x ON x.id=o.current_observation
), stats AS (
  SELECT portal, min(checked) AS first_day, max(checked) AS last_day, count(*) AS ads,
    count(*) FILTER(WHERE in_baseline) AS in_baseline, count(floor) AS floors,
    count(location) AS positions, count(*) FILTER(WHERE geo_source='geocoded') AS geocoded,
    count(address_text) AS address_fields,
    count(*) FILTER(WHERE address_text ~ '[0-9]') AS with_digits,
    count(*) FILTER(WHERE address_text ~ '№') AS with_number_sign,
    count(*) FILTER(WHERE address_text ~* '^ *(ул|бул|пл)[. ]|^ *(улица|площад|булевард) ') AS typed_start,
    count(*) FILTER(WHERE address_text ~* '[а-я][. ]+[0-9]{1,3}[а-я]? *$') AS possible_trailing_number,
    count(description) AS descriptions,
    count(*) FILTER(WHERE description ~* '\m(street|blvd|st\.|boulevard|road|square|ул\.|бул\.|пл\.)') AS street_token,
    count(*) FILTER(WHERE description ~* '\m(ground floor|first floor|floor|basement|партер|етаж|сутерен)') AS floor_token,
    count(*) FILTER(WHERE description ~* '\m(vat|ддс)\M') AS vat_token,
    count(*) FILTER(WHERE active) AS active_id, count(*) FILTER(WHERE terms) AS same_area_price,
    count(*) FILTER(WHERE terms AND same_ad) AS comparable,
    count(*) FILTER(WHERE terms AND same_ad AND floor IS NOT NULL AND current_floor IS NULL) AS missing_current_floor,
    count(*) FILTER(WHERE terms AND same_ad AND floor<>current_floor) AS floor_disagrees,
    count(*) FILTER(WHERE terms AND same_ad AND location IS NOT NULL AND latest_pin IS NULL) AS missing_current_pin,
    count(*) FILTER(WHERE terms AND same_ad AND NOT ST_DWithin(location::geography,latest_pin::geography,25)) AS moved_25m
  FROM compared GROUP BY portal
)
SELECT json_object_agg(portal,to_jsonb(stats)-'portal' ORDER BY portal)::jsonb ||
  jsonb_build_object('manual',(
   SELECT jsonb_build_object('ads',count(*),'has_address',count(address),'urls',count(listing_url),
    'default_exact_flag',count(*) FILTER(WHERE is_exact),
    'home2u',count(*) FILTER(WHERE listing_url LIKE 'https://home2u.bg/en/property/%'),
    'any_history_url',count(*) FILTER(WHERE EXISTS(
      SELECT FROM offer_observations x WHERE x.canonical_url=u.listing_url)),
    'same_home2u_rental_price_and_size',count(*) FILTER(WHERE EXISTS(
      SELECT FROM offers o JOIN offer_observations x ON x.id=o.current_observation
      WHERE o.source='home2u' AND o.lifecycle='active' AND u.size_sqm=(x.fields->>'area_sqm')::numeric
        AND u.price_eur=(x.fields->>'price_eur')::numeric)))
   FROM retail_listings u))
FROM stats;
COMMIT;
