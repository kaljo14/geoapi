package handler

// Use the same winner ordering as the legacy listing endpoint. Build JSON only
// after selecting a page. Card joins use the current observation's primary key.
const marketCategory = `CASE WHEN lower(trim(property_type)) IN ('къща','къща/вила','вила','етаж от къща','house','houses','villa','villas','къщи')
    THEN 'Houses' ELSE CASE property_type
    WHEN 'Едностаен апартамент' THEN 'Studio'
    WHEN 'Двустаен апартамент' THEN '1-bedroom apartment'
    WHEN 'Тристаен апартамент' THEN '2-bedroom apartment'
    WHEN 'Четиристаен апартамент' THEN '3-bedroom apartment'
    WHEN 'Многостаен апартамент' THEN 'Large apartment'
    WHEN 'Многостаен' THEN 'Large apartment'
    WHEN '3-bedroom apartments' THEN '3-bedroom apartment'
    WHEN '1-bedroom apartments' THEN '1-bedroom apartment'
    WHEN '2-bedroom apartments' THEN '2-bedroom apartment'
    WHEN 'Large apartments' THEN 'Large apartment'
    WHEN 'Магазин' THEN 'Shop'
    WHEN 'Офис' THEN 'Office'
    WHEN 'Offices' THEN 'Office'
    WHEN 'Цех/Склад' THEN 'Workshop / warehouse'
    WHEN 'Парцел/Терен' THEN 'Land'
    WHEN 'Офис Сграда/Търговски център' THEN 'Commercial building'
    ELSE coalesce(property_type,'Other') END END`

const marketPropertyFilters = `(@district::text='' OR neighborhood=@district)
   AND (@type::text='' OR category=@type)
   AND (@max::float8 IS NULL OR price_eur<=@max)
   AND (@min::float8 IS NULL OR coalesce(area_max_sqm,area_sqm,0)>=@min)
   AND (@rate::float8 IS NULL OR price_per_sqm<=@rate)
   AND (@min_price::float8 IS NULL OR price_eur>=@min_price)
   AND (@max_area::float8 IS NULL OR area_sqm<=@max_area)
   AND (@min_rate::float8 IS NULL OR price_per_sqm>=@min_rate)
   AND (@vat::text='' OR coalesce(nullif(vat,''),'unknown')=@vat)
   AND (@query::text='' OR strpos(lower(concat_ws(' ',category,property_type,neighborhood,external_id,address_text)),@query)>0)`

const marketBase = marketWinners + `, listings AS NOT MATERIALIZED (
 SELECT ` + marketListingFields

// Keep the internal location rule and pricing eligibility out of card JSON
// and the rental archive UNION.
const analyticsBase = marketWinners + `, listings AS NOT MATERIALIZED (
 SELECT o.location_rule, ` + askingTerms + ` AS right_terms, ` + marketListingFields

const askingTerms = `(b.fields->>'currency'='EUR' AND
 ((@sale::boolean AND b.fields->>'transaction'='sale' AND b.fields->>'period'='total')
  OR (NOT @sale::boolean AND b.fields->>'transaction'='rent' AND b.fields->>'period'='month')))`

// Use the latest scheduled complete observation at both the neighborhood
// benchmark and Monitor. Keep all active ads in counts and coverage.
const askingClocks = `, asking_clocks AS MATERIALIZED (
 SELECT s.source,s.last_successful_cursor AS observed
 FROM sources s
 WHERE s.source=ANY(@sources)
   AND s.last_successful_cursor >= (@askingDue::jsonb->>s.source)::timestamptz
   AND EXISTS(SELECT FROM ingestion_runs r WHERE r.status='complete' AND r.mode='collect'
       AND r.source=s.source AND r.observed_at=s.last_successful_cursor)
)`

const marketWinners = `WITH grouped AS (
 SELECT o.source, o.external_id, o.property_group,
   row_number() OVER (PARTITION BY o.property_group ORDER BY
     o.missing_count, o.location IS NULL, b.fields->>'price_eur' IS NULL, o.source,o.external_id) AS rank
 FROM located_offers o JOIN offer_observations b ON b.id=o.current_observation
 WHERE o.property_group IS NOT NULL AND o.lifecycle='active' AND o.source=ANY(@sources)
), winners AS NOT MATERIALIZED (
 ` + screenedLocations + `
 WHERE o.source=ANY(@sources)
   AND ((@view::text IN ('detail','comparables') AND o.source=@offerSource::text AND o.external_id=@offer::text)
        OR NOT EXISTS (SELECT FROM grouped g WHERE g.source=o.source AND g.external_id=o.external_id AND g.rank>1))
)`

const marketListingFields = `o.source, o.external_id, o.lifecycle, o.location, o.first_seen, o.last_seen, o.missing_count, o.property_group,
    coalesce(o.location_rule,b.geo_source) AS geo_source, b.canonical_url AS url, b.fields->>'image_url' AS image_url, b.fields->'image_urls' AS image_urls,
    b.fields->'reposts' AS reposts, b.fields->>'property_type' AS property_type,
    coalesce(@aliases::jsonb->>lower(trim(b.fields->>'neighborhood')),trim(b.fields->>'neighborhood')) AS neighborhood, b.fields->>'address_text' AS address_text,
    nullif(b.fields->>'area_sqm','')::numeric AS area_sqm,
    nullif(b.fields->>'area_max_sqm','')::numeric AS area_max_sqm,
    coalesce((b.fields->>'price_from')::boolean,false) AS price_from, b.fields->>'vat' AS vat,
    (b.fields->>'price_eur')::numeric AS price_eur, (b.fields->>'price_usd')::numeric AS price_usd,
    (b.fields->>'floor')::int AS floor
 FROM winners o JOIN offer_observations b ON b.id=o.current_observation
 /* rental archive */
), categorized AS NOT MATERIALIZED (
 SELECT l.*, ` + marketCategory + ` AS category,
    CASE WHEN NOT price_from AND area_max_sqm IS NULL THEN round(price_eur/nullif(area_sqm,0),2) END AS price_per_sqm
 FROM listings l
), filtered AS NOT MATERIALIZED (
 SELECT l.* FROM categorized l
 WHERE (@source::text='' OR l.source=@source)
   AND ` + marketPropertyFilters + `
   AND (@location::text='' OR (location IS NOT NULL)=(@location='mapped'))
   AND (@polygon::text IS NULL OR ST_Covers(ST_MakeValid(ST_GeomFromGeoJSON(@polygon::text)),location))
   AND (@allowedTypes::text[] IS NULL OR category=ANY(@allowedTypes::text[]))
   AND (NOT @watched::boolean OR (split_part(l.source,'_',1)||':'||external_id)=ANY(@stars::text[])
        OR CASE WHEN @searchTypes::text[] IS NOT NULL THEN category=ANY(@searchTypes::text[])
        ELSE EXISTS (
        SELECT FROM jsonb_to_recordset(@searches::jsonb) AS f(source text,type text,district text,location text,query text,max numeric,min numeric,rate numeric,polygon jsonb,
          min_price numeric,max_area numeric,min_rate numeric,vat text)
        WHERE (coalesce(f.source,'')='' OR f.source=split_part(l.source,'_',1))
          AND (coalesce(f.district,'')='' OR neighborhood=f.district)
          AND (coalesce(f.type,'')='' OR category=f.type)
          AND (coalesce(f.location,'')='' OR (l.location IS NOT NULL)=(f.location='mapped'))
          AND (f.max IS NULL OR price_eur<=f.max)
          AND (f.min IS NULL OR coalesce(area_max_sqm,area_sqm,0)>=f.min)
          AND (f.rate IS NULL OR price_per_sqm<=f.rate)
          AND (f.min_price IS NULL OR price_eur>=f.min_price)
          AND (f.max_area IS NULL OR area_sqm<=f.max_area)
          AND (f.min_rate IS NULL OR price_per_sqm>=f.min_rate)
          AND (coalesce(f.vat,'')='' OR coalesce(nullif(l.vat,''),'unknown')=f.vat)
          AND (CASE WHEN jsonb_array_length(f.polygon)>=3 THEN ST_Covers(ST_MakeValid(ST_GeomFromGeoJSON(
            jsonb_build_object('type','Polygon','coordinates',jsonb_build_array(f.polygon||jsonb_build_array(f.polygon->0))))),l.location)
            ELSE true END)
          AND (coalesce(f.query,'')='' OR strpos(lower(concat_ws(' ',category,property_type,neighborhood,external_id,address_text)),lower(f.query))>0)
   ) END)
)`

const marketRentalArchive = `UNION ALL (
 SELECT DISTINCT ON (a.source,a.offer_id)
    a.source,a.offer_id::text,'historical',NULL::geometry,NULL::timestamptz,a.scraped_at,0,NULL::uuid,
    'unknown',a.url,NULL::text,NULL::jsonb,NULL::jsonb,a.property_type,coalesce(@aliases::jsonb->>lower(trim(a.neighborhood)),trim(a.neighborhood)),NULL::text,
    a.area_sqm,NULL::numeric,false,NULL::text,a.price_eur,NULL::numeric,a.floor
 FROM rental_baselines a
 WHERE a.source=ANY(@sources) AND a.offer_id IS NOT NULL
   AND NOT EXISTS (SELECT FROM offers o WHERE o.source=a.source AND o.external_id=a.offer_id::text)
 ORDER BY a.source,a.offer_id,a.scraped_at DESC NULLS LAST,a.url)`

const marketLocationFilters = `(@source::text='' OR l.source=@source)
   AND (@location::text='' OR (l.location IS NOT NULL)=(@location='mapped'))
   AND (@polygon::text IS NULL OR ST_Covers(ST_MakeValid(ST_GeomFromGeoJSON(@polygon::text)),l.location))`

const marketCard = `(to_jsonb(p)-'external_id'-'location'-'last_seen'-'property_group'-'category') ||
  CASE WHEN p.lifecycle<>'historical' AND @pinIssues::jsonb ? (p.source||':'||p.external_id)
    THEN jsonb_build_object('hiddenPin',@pinIssues::jsonb->>(p.source||':'||p.external_id))
    ELSE '{}'::jsonb END ||
  jsonb_build_object('source',split_part(p.source,'_',1), 'offer_id',p.external_id::bigint,
   'image_urls',coalesce((SELECT CASE WHEN p.lifecycle='active' THEN ` + galleryPreview + ` ELSE ` + galleryURLs + ` END FROM offer_galleries g
     WHERE g.source=p.source AND g.external_id=p.external_id AND g.canonical_url=p.url),p.image_urls),
   'lat',ST_Y(p.location), 'lng',ST_X(p.location), 'scraped_at',p.last_seen, 'history','[]'::jsonb,
   'resolution',NULL::jsonb /* card resolution */,
   'other_listings',(SELECT jsonb_agg(jsonb_build_object('source',split_part(g.source,'_',1),
     'offer_id',g.external_id::bigint,'url',obs.canonical_url) ORDER BY g.rank)
     FROM grouped g JOIN offers alt USING(source,external_id)
     JOIN offer_observations obs ON obs.id=alt.current_observation
     WHERE g.property_group=p.property_group AND (g.source,g.external_id)<>(p.source,p.external_id)
       AND p.lifecycle='active'))`

// Withholding a raw point must also withhold the nearby buildings it
// suggested. Keep independent human decisions and their revision metadata.
const reviewedRentalResolution = `CASE
 WHEN rm.resolution IS NULL OR NOT (@pinIssues::jsonb ? (rm.source||':'||rm.external_id)) THEN rm.resolution
 WHEN rm.resolution->>'status' IN ('building_confirmed','unit_confirmed')
 THEN rm.resolution || '{"shared":false,"candidates":[]}'::jsonb
 ELSE (rm.resolution - ARRAY['building_id','unit_id','address','lat','lng']) ||
      '{"shared":false,"candidates":[],"status":"unlocated"}'::jsonb END`

const rentalCardResolution = `(SELECT ` + reviewedRentalResolution + `
 FROM rental_map rm WHERE rm.source=p.source AND rm.external_id=p.external_id AND p.lifecycle='active')`

// Endpoint matches and individual price changes must agree on comparable terms.
const comparableTerms = `coalesce((e.old_values->>'price_from')::boolean,false)=coalesce((e.new_values->>'price_from')::boolean,false)
      AND e.old_values->>'vat' IS NOT DISTINCT FROM e.new_values->>'vat'
      AND e.old_values->>'currency' IS NOT DISTINCT FROM e.new_values->>'currency'
      AND coalesce(e.old_values->>'currency','EUR') IN ('EUR','USD')
      AND e.old_values->>'period' IS NOT DISTINCT FROM e.new_values->>'period'
      AND e.old_values->>'transaction' IS NOT DISTINCT FROM e.new_values->>'transaction'
      AND e.old_values->>'property_type' IS NOT DISTINCT FROM e.new_values->>'property_type'
      AND (e.old_values->>'floor' IS NULL OR e.new_values->>'floor' IS NULL
        OR (e.old_values->>'floor')::numeric=(e.new_values->>'floor')::numeric)
      AND nullif(e.old_values->>'area_sqm','')::numeric>0
      AND nullif(e.old_values->>'area_sqm','')::numeric=nullif(e.new_values->>'area_sqm','')::numeric
      AND e.old_values->>'area_max_sqm' IS NULL AND e.new_values->>'area_max_sqm' IS NULL`

// Filter runs and baseline events before reading observations. Without the
// lateral barrier PostgreSQL probes the event index for every observation.
// The summary shares this result between the counts and the visible cards.
const firstInventory = `, first_inventory AS (
 SELECT DISTINCT ON (source,scope_hash) id
 FROM ingestion_runs WHERE source=ANY(@sources) AND status='complete'
 ORDER BY source,scope_hash,observed_at,id
)`

const marketMovement = `CASE WHEN e.transition='price_changed'
      AND prices.previous>0 AND prices.current>0
      AND ` + comparableTerms + `
      THEN 100*(prices.current/prices.previous-1) END`

const marketEventJoins = ` FROM ingestion_runs run JOIN offer_events e ON e.run_id=run.id
 JOIN LATERAL (
    SELECT source,external_id FROM offer_observations WHERE id=e.observation_id OFFSET 0
 ) obs ON true
 CROSS JOIN LATERAL (
   SELECT CASE WHEN e.old_values->>'currency'='USD' THEN 'price_usd' ELSE 'price_eur' END AS field
 ) price_field
 CROSS JOIN LATERAL (
   SELECT (e.old_values->>price_field.field)::numeric AS previous,
          (e.new_values->>price_field.field)::numeric AS current
 ) prices`

const marketEventConditions = ` WHERE run.source=ANY(@sources) AND run.status='complete' AND run.mode='collect'
   AND (e.transition<>'new' OR NOT EXISTS (SELECT FROM first_inventory WHERE id=run.id))
   AND run.observed_at IS NOT NULL
   AND (@through::timestamptz IS NULL OR run.observed_at<@through)
   AND (@publishedFrom::timestamptz IS NULL OR coalesce(run.ended_at,run.started_at)>=@publishedFrom)
   AND (@publishedThrough::timestamptz IS NULL OR coalesce(run.ended_at,run.started_at)<@publishedThrough)`

// As with analyticsEvents, keep the run and observation lookups together
// before joining their keys to the current inventory, including withdrawals.
const marketEvents = firstInventory + `, period_events AS (
 SELECT e.id, run.observed_at AS at, obs.source, obs.external_id, e.transition AS kind,
    e.old_values AS before, e.new_values AS after, ` + marketMovement + ` AS movement
 ` + marketEventJoins + `
 ` + marketEventConditions + `
   AND (@from::timestamptz IS NULL OR run.observed_at>=@from)
 OFFSET 0
), event_changes AS MATERIALIZED (
 SELECT obs.* FROM period_events obs
 JOIN filtered l ON l.source=obs.source AND l.external_id=obs.external_id
), changes AS NOT MATERIALIZED (
 SELECT e.*, CASE WHEN movement<0 THEN 'cut' WHEN movement>0 THEN 'increase' ELSE kind END AS label
 FROM event_changes e
), selected_changes AS NOT MATERIALIZED (
 SELECT * FROM changes
 WHERE (@kind::text='' OR label=@kind OR (@kind='price_changes' AND kind='price_changed'))
   AND NOT (id::text=ANY(@reviewed::text[])) AND (@percent::float8 IS NULL OR abs(movement)>=@percent)
)`

const marketEventPage = `, event_page AS MATERIALIZED (
 SELECT * FROM selected_changes
 WHERE (@afterID::bigint IS NULL OR (at,id)<(@afterTime::timestamptz,@afterID))
 ORDER BY at DESC,id DESC LIMIT (@limit::int+1)
), page AS MATERIALIZED (
 SELECT * FROM event_page ORDER BY at DESC,id DESC LIMIT @limit
), card_keys AS (
 SELECT DISTINCT source, external_id FROM page
), cards AS (
 SELECT ` + marketCard + ` AS card FROM categorized p JOIN card_keys USING (source,external_id)
)`

const marketMeta = ", " + marketMetaCTE
const marketMetaQuery = "WITH " + marketMetaCTE
const marketMetaCTE = `meta AS (
 SELECT coalesce(jsonb_object_agg(split_part(s.source,'_',1),s.last_successful_cursor),'{}'::jsonb) AS clocks,
   coalesce(jsonb_object_agg(split_part(s.source,'_',1),latest.status),'{}'::jsonb) AS scan_status,
   coalesce(jsonb_object_agg(split_part(s.source,'_',1),latest.counts)
     FILTER (WHERE latest.status='running' AND latest.counts ? 'phase'),'{}'::jsonb) AS scan_progress,
   max(s.last_successful_cursor) AS observed_at,
   coalesce(string_agg(s.source||':'||coalesce(s.last_successful_cursor::text,''),',' ORDER BY s.source),'') AS version
 FROM sources s LEFT JOIN LATERAL (
    SELECT status,counts FROM ingestion_runs WHERE source=s.source ORDER BY started_at DESC LIMIT 1
 ) latest ON true
 WHERE s.source=ANY(@sources)
)`

const marketSummaryStats = `, active_totals AS (
 SELECT count(*) AS total,count(*) FILTER (WHERE location IS NULL) AS unplaced
 FROM filtered WHERE lifecycle='active'
)`

const marketEventResult = `, event_coverage AS (
 SELECT count(*)>0 AS covered,coalesce(bool_and(f.id IS NOT NULL),false) AS baseline_only
 FROM ingestion_runs r LEFT JOIN first_inventory f ON f.id=r.id
 WHERE source=ANY(@sources) AND mode='collect' AND status='complete'
   AND (@source='' OR source=@source) AND (@from::timestamptz IS NULL OR observed_at>=@from)
   AND (@through::timestamptz IS NULL OR observed_at<@through)
   AND (@publishedFrom::timestamptz IS NULL OR coalesce(ended_at,started_at)>=@publishedFrom)
   AND (@publishedThrough::timestamptz IS NULL OR coalesce(ended_at,started_at)<@publishedThrough)
)
 SELECT to_jsonb(meta)||to_jsonb(event_coverage)||jsonb_build_object(
   'offers',coalesce((SELECT jsonb_agg(card) FROM cards),'[]'::jsonb),
   'events',coalesce((SELECT jsonb_agg(
    jsonb_build_object('id',id::text,'at',at,'source',split_part(source,'_',1),
    'offer_id',external_id::bigint,'kind',kind,'before',before,'after',after)
    ORDER BY at DESC,id DESC) FROM page),'[]'::jsonb),
   'next_event',CASE WHEN (SELECT count(*) FROM event_page)>@limit THEN
    (SELECT jsonb_build_object('after_time',at,'after_id',id::text) FROM page ORDER BY at,id LIMIT 1) END`

const marketSummaryFields = `,
   'counts',coalesce((SELECT jsonb_object_agg(label,n) FROM (SELECT label,count(*) AS n FROM changes GROUP BY label) c),'{}'::jsonb),
   'active',(SELECT total FROM active_totals),
   'unplaced',(SELECT unplaced FROM active_totals)
`

const marketEventCardsEnd = ` ) FROM meta CROSS JOIN event_coverage`

const marketFacetsResult = `
, choices AS MATERIALIZED (
 SELECT category,neighborhood FROM categorized WHERE lifecycle='active' AND (@source::text='' OR source=@source)
 )
 SELECT jsonb_build_object('types',coalesce(jsonb_agg(DISTINCT category ORDER BY category),'[]'::jsonb),
   'areas',(SELECT coalesce(jsonb_agg(to_jsonb(a) ORDER BY neighborhood),'[]'::jsonb)
     FROM (SELECT neighborhood,count(*) FROM choices WHERE neighborhood<>'' GROUP BY neighborhood) a))
 FROM choices`

const marketAreasResult = `
 SELECT jsonb_build_object('areas',coalesce((SELECT jsonb_agg(to_jsonb(a) ORDER BY a.count DESC,a.neighborhood)
 FROM (SELECT neighborhood,count(*) FROM filtered WHERE lifecycle='active' AND neighborhood<>'' GROUP BY neighborhood
       ORDER BY count(*) DESC,neighborhood LIMIT 12) a),'[]'::jsonb))`

const marketInventoryPage = `, inventory_page AS MATERIALIZED (
 SELECT * FROM filtered
 WHERE (CASE @view::text WHEN 'archive' THEN lifecycle <> 'active' WHEN 'watchlist' THEN true ELSE lifecycle='active' END)
   AND (@view<>'no-pin' OR location IS NULL)
   AND (@afterSource::text='' OR (source,external_id)>(@afterSource,@afterOffer::text))
   AND (coalesce(cardinality(@bounds::float8[]),0)=0 OR
        location && ST_MakeEnvelope((@bounds::float8[])[1],(@bounds::float8[])[2],(@bounds::float8[])[3],(@bounds::float8[])[4],4326))
 ORDER BY source,external_id LIMIT (@limit::int+1)
), cards AS (
 SELECT source,external_id,` + marketCard + ` AS card
 FROM (SELECT * FROM inventory_page ORDER BY source,external_id LIMIT @limit) p
)`

const marketInventoryResult = `
 SELECT to_jsonb(meta)||jsonb_build_object(
   'offers',coalesce((SELECT jsonb_agg(card ORDER BY source,external_id) FROM cards),'[]'::jsonb),
   'next_offer',CASE WHEN (SELECT count(*) FROM inventory_page)>@limit THEN
     (SELECT jsonb_build_object('after_source',source,'after_offer',external_id)
      FROM cards ORDER BY source DESC,external_id DESC LIMIT 1) END
 ) FROM meta`

// A viewport either returns every point within its cap or covers the entire
// viewport with a fixed grid. No sources or districts disappear at the cap.
// Overview totals follow advertised neighborhoods, including unpinned offers.
// Panning across a boundary must not change its count.
const marketNeighborhoodCounts = `, area_counts AS (
 SELECT neighborhood,count(*) AS count,count(*) FILTER (WHERE location IS NULL) AS unplaced
 FROM filtered WHERE lifecycle='active' GROUP BY neighborhood
)
 SELECT to_jsonb(meta)||jsonb_build_object(
   'areas',coalesce((SELECT jsonb_agg(jsonb_build_object('neighborhood',neighborhood,'count',count))
                     FROM area_counts WHERE neighborhood<>''),'[]'::jsonb),
   'active',coalesce((SELECT sum(count) FROM area_counts),0),
   'unplaced',coalesce((SELECT sum(unplaced) FROM area_counts),0)
 ) FROM meta`

const marketViewport = `, extent AS (
 SELECT (@bounds::float8[])[1] AS west, (@bounds::float8[])[2] AS south,
        (@bounds::float8[])[3] AS east, (@bounds::float8[])[4] AS north
),
 viewport_base AS NOT MATERIALIZED (
 SELECT source,external_id,location FROM filtered WHERE lifecycle='active'
), viewport_counts AS (
 SELECT count(*) AS active, count(*) FILTER (WHERE location IS NULL) AS unplaced FROM viewport_base
), visible AS MATERIALIZED (
 SELECT l.* FROM viewport_base l CROSS JOIN extent
 WHERE location && ST_MakeEnvelope(west,south,east,north,4326)
), density AS (
 SELECT count(*) AS total, @cluster::boolean OR (NOT @pins::boolean AND count(*)>@limit::int) AS clustered FROM visible
), cells AS (
 SELECT least(7,floor(8*(ST_X(location)-west)/(east-west))) AS x,
        least(7,floor(8*(ST_Y(location)-south)/(north-south))) AS y,
        avg(ST_X(location)) AS lng, avg(ST_Y(location)) AS lat, count(*) AS count
 FROM visible CROSS JOIN extent CROSS JOIN density WHERE clustered GROUP BY 1,2
), visible_page AS MATERIALIZED (
 SELECT v.* FROM visible v CROSS JOIN density WHERE NOT clustered
 AND (@afterSource::text='' OR (source,external_id)>(@afterSource,@afterOffer::text))
 ORDER BY source,external_id LIMIT (@limit::int+1)
), cards AS (
 SELECT p.source,p.external_id,` + marketCard + ` AS card
 FROM categorized p JOIN (
   SELECT source,external_id FROM visible_page ORDER BY source,external_id LIMIT @limit
 ) selected USING(source,external_id)
)`

const marketViewportResult = `
 SELECT to_jsonb(meta)||jsonb_build_object(
   'offers',coalesce((SELECT jsonb_agg(card ORDER BY source,external_id) FROM cards),'[]'::jsonb),
   'next_offer',CASE WHEN (SELECT count(*) FROM visible_page)>@limit THEN
     (SELECT jsonb_build_object('after_source',source,'after_offer',external_id)
      FROM cards ORDER BY source DESC,external_id DESC LIMIT 1) END,
   'clusters',coalesce((SELECT jsonb_agg(to_jsonb(cells)-'x'-'y') FROM cells),'[]'::jsonb),
   'total',(SELECT total FROM density),
   'active',(SELECT active FROM viewport_counts),
   'unplaced',(SELECT unplaced FROM viewport_counts)
 ) FROM meta`

// Use the same grouped inventory and location rule as the map. Count each
// listing once, independently of how often it was observed in the trend period.
const marketListingStats = `, listing_stats AS MATERIALIZED (
 SELECT f.source,f.external_id,f.neighborhood,f.category,f.last_seen,f.right_terms,
   CASE WHEN NOT f.price_from AND f.price_usd IS NULL AND f.price_eur>0 THEN f.price_eur END AS ask,
   CASE WHEN f.price_usd IS NULL AND f.area_sqm>0 AND f.price_eur>0 THEN nullif(f.price_per_sqm,0) END AS price_per_sqm,
   coalesce(nullif(f.vat,''),'unknown') AS terms,f.missing_count,f.lifecycle,f.location IS NOT NULL AS pinned,
   f.location IS NOT NULL AND f.location_rule IS NOT NULL AS reviewed,
   greatest(0,floor(extract(epoch FROM (f.last_seen-f.first_seen))/86400)) AS span
 FROM filtered f
), listing_coverage AS (
 SELECT count(*) AS scraped, count(*) FILTER (WHERE lifecycle='active') AS active,
   count(*) FILTER (WHERE lifecycle='active' AND pinned) AS pinned,
   count(*) FILTER (WHERE lifecycle='active' AND missing_count>0) AS missing,
   count(*) FILTER (WHERE lifecycle='withdrawn') AS withdrawn
 FROM listing_stats
)`

const marketRates = `count(price_per_sqm) AS n,
   round((percentile_cont(.25) WITHIN GROUP (ORDER BY price_per_sqm))::numeric,2) AS low,
   round((percentile_cont(.5) WITHIN GROUP (ORDER BY price_per_sqm))::numeric,2) AS median,
   round((percentile_cont(.75) WITHIN GROUP (ORDER BY price_per_sqm))::numeric,2) AS high`

// Current pricing follows the same portal clocks and zero-miss rule as
// the map. Retain active counts even when no current prices qualify.
const currentStats = `, active_stats AS MATERIALIZED (
 SELECT a.source,a.category,a.neighborhood,a.terms,a.pinned,a.reviewed,a.span,
   CASE WHEN c.observed IS NOT NULL THEN a.ask END AS ask,
   CASE WHEN c.observed IS NOT NULL AND a.price_per_sqm>0 THEN a.price_per_sqm END AS price_per_sqm
 FROM listing_stats a LEFT JOIN asking_clocks c
   ON c.source=a.source AND a.last_seen=c.observed AND a.missing_count=0 AND a.right_terms
 WHERE a.lifecycle='active'
)`

const currentRates = `count(price_per_sqm) AS n,
   CASE WHEN count(price_per_sqm)>=10 THEN round((percentile_cont(.25) WITHIN GROUP (ORDER BY price_per_sqm))::numeric,2) END AS low,
   CASE WHEN count(price_per_sqm)>=10 THEN round((percentile_cont(.5) WITHIN GROUP (ORDER BY price_per_sqm))::numeric,2) END AS median,
   CASE WHEN count(price_per_sqm)>=10 THEN round((percentile_cont(.75) WITHIN GROUP (ORDER BY price_per_sqm))::numeric,2) END AS high`

// Keep the event lookup inside the period query. Without the OFFSET barrier
// PostgreSQL can move the listing_stats join inside the lateral observation
// lookup and rescan the entire filtered inventory once per event.
const analyticsEvents = `, period_events AS (
 SELECT run.observed_at AS at,e.transition AS kind,obs.source,obs.external_id,` + marketMovement + ` AS movement
 ` + marketEventJoins + `
 CROSS JOIN period
 ` + marketEventConditions + `
   AND (@source='' OR run.source=@source) AND (since IS NULL OR run.observed_at>=since)
 OFFSET 0
)`

const analyticsDaily = `, period AS (
 SELECT coalesce(
   ((@from::timestamptz AT TIME ZONE 'Europe/Sofia') -
     (((@through::timestamptz - interval '1 microsecond') AT TIME ZONE 'Europe/Sofia')::date
       - (@from AT TIME ZONE 'Europe/Sofia')::date + 1) * interval '1 day') AT TIME ZONE 'Europe/Sofia',
   @from) AS since
)` + analyticsEvents + `, movements AS (
 SELECT e.at,e.kind,split_part(l.source,'_',1) AS portal,l.external_id,l.neighborhood,e.movement
 FROM period_events e JOIN listing_stats l USING(source,external_id)
 ), reductions AS (
  SELECT portal,external_id,neighborhood,count(*) AS edits,round(min(movement),2) AS largest
  FROM movements WHERE movement<0 AND (@from::timestamptz IS NULL OR at>=@from)
  GROUP BY portal,external_id,neighborhood
 ), district_activity AS (
  SELECT neighborhood,count(*) FILTER (WHERE movement<0) AS cuts,
    count(*) FILTER (WHERE kind='new') AS new_count,count(*) FILTER (WHERE kind='withdrawn') AS withdrawn
  FROM movements WHERE @from::timestamptz IS NULL OR at>=@from GROUP BY neighborhood
 )`

const analyticsDays = `, daily AS (
 SELECT (at AT TIME ZONE 'Europe/Sofia')::date AS day,
   coalesce(at<@from,false) AS previous,
   CASE WHEN movement<0 THEN 'cut' WHEN movement>0 THEN 'increase' ELSE kind END AS label,count(*)
 FROM movements GROUP BY 1,2,3 ORDER BY day DESC,label LIMIT 6000
)`

const analyticsScans = `, period_scans AS (
 SELECT split_part(source,'_',1) AS source,coalesce(observed_at,started_at) AS at,status,
   coalesce(coalesce(observed_at,started_at)<@from,false) AS previous,
   counts->'total' AS total,counts->'unplaced' AS unplaced,
   EXISTS (SELECT FROM first_inventory f WHERE f.id=ingestion_runs.id) AS baseline
 FROM ingestion_runs CROSS JOIN period WHERE source=ANY(@sources) AND mode='collect' AND (@source='' OR source=@source)
   AND (since IS NULL OR coalesce(observed_at,started_at)>=since)
   AND (@through::timestamptz IS NULL OR coalesce(observed_at,started_at)<@through)
), recent_scans AS (
 SELECT * FROM period_scans WHERE NOT previous
 ORDER BY at DESC LIMIT 50
), scan_days AS (
 SELECT (at AT TIME ZONE 'Europe/Sofia')::date AS day,previous,
   count(*) FILTER (WHERE status='complete') AS completed,
   count(DISTINCT source) FILTER (WHERE status='complete') AS portals,
   count(*) FILTER (WHERE baseline) AS baselines
 FROM period_scans GROUP BY day,previous ORDER BY day DESC LIMIT 3000
), scan_coverage AS (
 SELECT s.source,min(day) FILTER (WHERE status='complete') AS first_day,
   max(day) FILTER (WHERE status='complete') AS last_day,
   count(DISTINCT day) FILTER (WHERE status='complete') AS days,
   count(*) FILTER (WHERE status='complete') AS completed,count(*) FILTER (WHERE status='failed') AS failed
 FROM (SELECT split_part(name,'_',1) AS source FROM unnest(@sources::text[]) name WHERE @source='' OR name=@source) s
 LEFT JOIN (SELECT source,status,(at AT TIME ZONE 'Europe/Sofia')::date AS day FROM period_scans WHERE NOT previous) p USING(source)
 GROUP BY s.source
 )`

const analyticsTimelineFields = `
   'coverage',(SELECT jsonb_agg(to_jsonb(c) ORDER BY source) FROM scan_coverage c),
   'daily',coalesce((SELECT jsonb_agg(to_jsonb(d)-'previous' ORDER BY day DESC,label) FROM daily d WHERE NOT previous),'[]'::jsonb),
   'scan_days',coalesce((SELECT jsonb_agg(to_jsonb(d)-'previous' ORDER BY day DESC) FROM scan_days d WHERE NOT previous),'[]'::jsonb)`

const analyticsTrendFields = `
   'trends',coalesce((SELECT jsonb_agg(to_jsonb(t) ORDER BY source) FROM trend_results t),'[]'::jsonb)`

// The comparison chart needs only events and scan coverage in the supplied
// window. Skip the additional previous window, pricing, and snapshot matching.
const analyticsComparison = firstInventory + `, period AS (
 SELECT @from::timestamptz AS since
)` + analyticsEvents + `, movements AS (
 SELECT obs.at,obs.kind,obs.movement FROM period_events obs
 JOIN filtered l ON l.source=obs.source AND l.external_id=obs.external_id
)` + analyticsDays + analyticsScans + `
 SELECT jsonb_build_object('version',meta.version,` + analyticsTimelineFields + `) FROM meta`

const analyticsOverview = firstInventory + askingClocks + marketListingStats + currentStats + analyticsDaily + analyticsDays + analyticsScans + `, pricing AS (
 SELECT ` + currentRates + `,
   CASE WHEN count(ask)>=10 THEN round((percentile_cont(.5) WITHIN GROUP (ORDER BY ask))::numeric,2) END AS total_median,count(ask) AS total_n,
   CASE WHEN count(price_per_sqm)>=10 THEN round((percentile_cont(.1) WITHIN GROUP (ORDER BY price_per_sqm))::numeric,2) END AS p10,
   CASE WHEN count(price_per_sqm)>=10 THEN round((percentile_cont(.9) WITHIN GROUP (ORDER BY price_per_sqm))::numeric,2) END AS p90,
   round((percentile_cont(.5) WITHIN GROUP (ORDER BY span))::numeric,2) AS span,
   count(price_per_sqm) AS priced,count(*) AS offers,min(price_per_sqm) AS lo,max(price_per_sqm) AS hi,
   jsonb_build_array(count(*) FILTER (WHERE span<7),count(*) FILTER (WHERE span>=7 AND span<30),
     count(*) FILTER (WHERE span>=30 AND span<90),count(*) FILTER (WHERE span>=90)) AS duration
 FROM active_stats
), histogram AS (
 SELECT lo+(hi-lo)*i/10 AS low,lo+(hi-lo)*(i+1)/10 AS high,coalesce(b.total,0) AS count
 FROM pricing CROSS JOIN LATERAL generate_series(0,CASE WHEN lo=hi THEN 0 ELSE 9 END) i
 LEFT JOIN (
   SELECT CASE WHEN lo=hi THEN 0 ELSE least(9,width_bucket(price_per_sqm,lo,hi,10)-1) END AS bucket,count(*) AS total
   FROM active_stats CROSS JOIN pricing WHERE price_per_sqm IS NOT NULL GROUP BY 1
 ) b ON bucket=i WHERE priced>=10
)
 SELECT to_jsonb(meta)||jsonb_build_object(` + analyticsTimelineFields + `,
   'reduced_listings',(SELECT CASE WHEN count(*)>0 OR EXISTS (
      SELECT FROM period_scans WHERE NOT previous AND status='complete' AND NOT baseline
    ) THEN count(*) END FROM reductions),
   'reductions',coalesce((SELECT jsonb_agg(to_jsonb(r) ORDER BY largest,portal,external_id)
     FROM (SELECT * FROM reductions ORDER BY largest,portal,external_id LIMIT 10) r),'[]'::jsonb),
   'by_type',coalesce((SELECT jsonb_agg(to_jsonb(t) ORDER BY count DESC,category) FROM
     (SELECT category,count(*),` + currentRates + ` FROM active_stats GROUP BY category) t),'[]'::jsonb),
   'duration',(SELECT duration FROM pricing),
   'lifecycle',(SELECT jsonb_build_object('active',active,'missing',missing,'withdrawn',withdrawn) FROM listing_coverage),
   'vat',coalesce((SELECT jsonb_agg(to_jsonb(v) ORDER BY count DESC,terms) FROM
     (SELECT terms,count(*),` + currentRates + ` FROM active_stats GROUP BY terms) v),'[]'::jsonb),
   'histogram',coalesce((SELECT jsonb_agg(to_jsonb(h) ORDER BY low) FROM histogram h),'[]'::jsonb),
   'listing_coverage',(SELECT jsonb_build_object('scraped',scraped,'active',active,'pinned',pinned) FROM listing_coverage),
   'portal_coverage',coalesce((SELECT jsonb_agg(to_jsonb(p) ORDER BY active DESC,portal) FROM
     (SELECT split_part(source,'_',1) AS portal,count(*) AS active,count(*) FILTER (WHERE pinned) AS pinned,
             count(*) FILTER (WHERE reviewed) AS reviewed
      FROM active_stats GROUP BY portal) p),'[]'::jsonb),
   'previous_daily',coalesce((SELECT jsonb_agg(to_jsonb(d)-'previous' ORDER BY day DESC,label) FROM daily d WHERE previous),'[]'::jsonb),
   'scans',coalesce((SELECT jsonb_agg(to_jsonb(r)-'previous' ORDER BY at DESC) FROM recent_scans r),'[]'::jsonb),
   'previous_scan_days',coalesce((SELECT jsonb_agg(to_jsonb(d)-'previous' ORDER BY day DESC) FROM scan_days d WHERE previous),'[]'::jsonb),
   'districts',coalesce((SELECT jsonb_agg(to_jsonb(d) ORDER BY count DESC,name)
      FROM (SELECT neighborhood AS name,count(*),count(*) FILTER (WHERE NOT pinned) AS unpinned,
             count(*) FILTER(WHERE eligible) AS n,
             CASE WHEN count(*) FILTER(WHERE eligible)>=10 AND count(DISTINCT (category,terms)) FILTER(WHERE eligible)=1
               THEN round((percentile_cont(.5) WITHIN GROUP (ORDER BY price_per_sqm) FILTER(WHERE eligible))::numeric,2) END AS median,
             CASE WHEN count(*) FILTER(WHERE eligible)>=10 AND count(DISTINCT (category,terms)) FILTER(WHERE eligible)=1
               THEN round((percentile_cont(.25) WITHIN GROUP (ORDER BY price_per_sqm) FILTER(WHERE eligible))::numeric,2) END AS low,
             CASE WHEN count(*) FILTER(WHERE eligible)>=10 AND count(DISTINCT (category,terms)) FILTER(WHERE eligible)=1
               THEN round((percentile_cont(.75) WITHIN GROUP (ORDER BY price_per_sqm) FILTER(WHERE eligible))::numeric,2) END AS high,
             CASE WHEN count(*) FILTER(WHERE eligible)>=10 AND count(DISTINCT (category,terms)) FILTER(WHERE eligible)=1
               THEN round((percentile_cont(.5) WITHIN GROUP (ORDER BY ask) FILTER(WHERE eligible))::numeric,2) END AS total_median,
             round((percentile_cont(.5) WITHIN GROUP (ORDER BY span))::numeric,2) AS span,
             coalesce(max(cuts),0) AS cuts,coalesce(max(new_count),0) AS new_count,coalesce(max(withdrawn),0) AS withdrawn
            FROM (SELECT a.*, a.price_per_sqm IS NOT NULL AS eligible FROM active_stats a) districts
                 LEFT JOIN district_activity USING(neighborhood)
            WHERE ` + usableNeighborhood + ` GROUP BY neighborhood) d),'[]'::jsonb),
   'pricing',(SELECT to_jsonb(p)-'lo'-'hi'-'duration' FROM pricing p)
 )`

// Keep the full response for existing clients. Each optional part is a
// separate SQL statement so unopened sections cost no planning or query work.
func marketAnalyticsQuery(part string) string {
	switch part {
	case "overview":
		return analyticsBase + marketMeta + analyticsOverview + " FROM meta"
	case "trends":
		return marketMetaQuery + marketTrends + ` SELECT jsonb_build_object('version',meta.version,` + analyticsTrendFields + `) FROM meta`
	case "comparison":
		return marketBase + marketMeta + analyticsComparison
	default:
		return analyticsBase + marketMeta + marketTrends + analyticsOverview + ` || jsonb_build_object(` + analyticsTrendFields + `) FROM meta`
	}
}

func marketDetail(sale bool) string {
	baseline, shopDetails := "", ""
	if !sale {
		shopDetails = `, 'possible_duplicates', ` + marketShopDuplicates
		baseline = `
 UNION ALL
 SELECT scraped_at,price_eur,NULL::numeric,area_sqm,NULL::numeric,false,'unknown',url,true
 FROM rental_baselines WHERE source=@offerSource AND offer_id=@offer::bigint AND scraped_at IS NOT NULL`
	}
	return `, target AS (
 SELECT * FROM categorized WHERE source=@offerSource::text AND external_id=@offer::text
)` + marketAsking + `, history_samples AS (
 SELECT o.observed_at,(o.fields->>'price_eur')::numeric AS price_eur,(o.fields->>'price_usd')::numeric AS price_usd,
        nullif(o.fields->>'area_sqm','')::numeric AS area_sqm,
        (o.fields->>'area_max_sqm')::numeric AS area_max_sqm,
        coalesce((o.fields->>'price_from')::boolean,false) AS price_from,
        o.fields->>'vat' AS vat,o.canonical_url AS url,false AS baseline
 FROM offer_observations o
 WHERE o.source=@offerSource AND o.external_id=@offer
   AND EXISTS (SELECT FROM offer_events e WHERE e.observation_id=o.id
       AND e.transition IN ('new','price_changed','terms_changed','relisted'))
 ` + baseline + `
), history_ordered AS (
 SELECT *,lag(baseline) OVER w AS prior_baseline,
     lag(ROW(price_eur,price_usd,area_sqm,area_max_sqm,price_from,vat,url)) OVER w AS previous
 FROM history_samples WINDOW w AS (ORDER BY observed_at,baseline DESC)
), history AS (
 SELECT jsonb_agg(to_jsonb(h)-'previous'-'prior_baseline' ORDER BY observed_at DESC,baseline) AS points
 FROM (SELECT *, CASE WHEN NOT price_from AND area_max_sqm IS NULL THEN round(price_eur/nullif(area_sqm,0),2) END AS price_per_sqm
       FROM history_ordered WHERE prior_baseline IS NULL OR prior_baseline OR
          ROW(price_eur,price_usd,area_sqm,area_max_sqm,price_from,vat,url) IS DISTINCT FROM previous
       ORDER BY observed_at DESC,baseline LIMIT 100) h
), events AS (
 SELECT jsonb_agg(to_jsonb(e) ORDER BY at DESC,id::bigint DESC) AS items
 FROM (SELECT e.id::text,run.observed_at AS at,split_part(o.source,'_',1) AS source,
       o.external_id::bigint AS offer_id,e.transition AS kind,e.old_values AS before,e.new_values AS after
    FROM offer_observations o JOIN offer_events e ON e.observation_id=o.id
    JOIN ingestion_runs run ON run.id=e.run_id
    WHERE o.source=@offerSource AND o.external_id=@offer AND run.status='complete' AND run.mode='collect'
    ORDER BY run.observed_at DESC,e.id DESC LIMIT 50) e
)
 SELECT jsonb_build_object(
   'offers',coalesce((SELECT jsonb_agg((` + marketCard + `) ||
       jsonb_build_object('history',coalesce((SELECT points FROM history),'[]'::jsonb),
                          'asking',(SELECT summary FROM asking),
                          'commercial_evidence',(SELECT e.detail FROM current_commercial_evidence e
                            WHERE e.source=p.source AND e.external_id=p.external_id),
                          'street_clue',` + marketStreetDetail + shopDetails + `)) FROM target p),'[]'::jsonb),
   'events',coalesce((SELECT items FROM events),'[]'::jsonb))`
}

// Compare the entire city with one district, independent of paging and viewport.
// Materialize just the current pricing fields before checking eligibility.
// Pushing those predicates into the history join can cause a nested scan
// of all qualifying historical observations for every active offer.
const neighborhoodResult = askingClocks + `, evaluated AS MATERIALIZED (
 SELECT neighborhood, category, vat, price_per_sqm, source, last_seen, price_usd, area_sqm
 FROM categorized JOIN asking_clocks USING(source) WHERE lifecycle='active' AND missing_count=0 AND last_seen=observed
), priced AS MATERIALIZED (
 SELECT neighborhood, category, coalesce(nullif(vat,''),'unknown') AS terms, price_per_sqm AS rate, source, last_seen
 FROM evaluated WHERE price_per_sqm>0
   AND price_usd IS NULL AND area_sqm>0 AND ` + usableNeighborhood + `
   AND category IN ('Studio','1-bedroom apartment','2-bedroom apartment','3-bedroom apartment','Large apartment','Houses')
   AND (@type::text='' OR category=@type)
), city AS (
 SELECT category,terms,count(*) AS city_n,round((percentile_cont(.5) WITHIN GROUP (ORDER BY rate))::numeric,2) AS city_median
 FROM priced GROUP BY category,terms
), local_prices AS (
 SELECT category,terms,count(*) AS n,count(DISTINCT source) AS portals,max(last_seen) AS latest,
   CASE WHEN count(*)>=10 THEN round((percentile_cont(.25) WITHIN GROUP (ORDER BY rate))::numeric,2) END AS low,
   CASE WHEN count(*)>=10 THEN round((percentile_cont(.5) WITHIN GROUP (ORDER BY rate))::numeric,2) END AS median,
   CASE WHEN count(*)>=10 THEN round((percentile_cont(.75) WITHIN GROUP (ORDER BY rate))::numeric,2) END AS high
 FROM priced WHERE neighborhood=@district GROUP BY category,terms
)
 SELECT jsonb_build_object('benchmarks',coalesce(jsonb_agg(to_jsonb(b) ORDER BY n DESC,category,terms),'[]'::jsonb))
 FROM (SELECT l.*,city_n,CASE WHEN city_n>=10 THEN city_median END AS city_median
 FROM local_prices l JOIN city USING(category,terms)) b`
