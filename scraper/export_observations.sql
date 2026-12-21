-- Use psql -X -q -v ON_ERROR_STOP=1 -v market=sale
-- -v from_day=2026-12-18 -v until_day=2026-12-20 -f scraper/export_observations.sql
-- Dates are Sofia calendar boundaries. The upper date is exclusive.
COPY (
    SELECT
        r.source,
        r.id AS run_id,
        r.scope_hash,
        r.mode,
        r.status,
        r.parser_version,
        r.started_at,
        r.observed_at AS scan_observed_at,
        r.ended_at,
        r.counts->>'total' AS scan_total,
        r.counts->>'unplaced' AS scan_unplaced,
        r.artifact_ref,
        b.external_id,
        b.observed_at AS listing_observed_at,
        b.canonical_url,
        b.geo_source,
        b.quality,
        b.fields->>'transaction' AS transaction,
        b.fields->>'property_type' AS property_type,
        b.fields->>'neighborhood' AS neighborhood,
        b.fields->>'lat' AS latitude,
        b.fields->>'lng' AS longitude,
        b.fields->>'floor' AS floor,
        b.fields->>'area_sqm' AS area_sqm,
        b.fields->>'area_max_sqm' AS area_max_sqm,
        b.fields->>'price_eur' AS price_eur,
        b.fields->>'price_usd' AS price_usd,
        b.fields->>'currency' AS currency,
        b.fields->>'period' AS price_period,
        b.fields->>'price_from' AS price_from,
        b.fields->>'vat' AS vat
    FROM ingestion_runs r
    LEFT JOIN offer_observations b ON b.run_id = r.id AND r.status = 'complete'
    WHERE (CASE WHEN right(r.source, 5) = '_sale' THEN 'sale' ELSE 'rent' END) = :'market'
      AND coalesce(r.observed_at, r.started_at) >= (:'from_day'::date::timestamp AT TIME ZONE 'Europe/Sofia')
      AND coalesce(r.observed_at, r.started_at) < (:'until_day'::date::timestamp AT TIME ZONE 'Europe/Sofia')
    ORDER BY coalesce(r.observed_at, r.started_at), r.source, r.id, b.external_id
) TO STDOUT WITH (FORMAT csv, HEADER true);
