-- Only write if the target is still the exact current, unplaced offer.
WITH page AS (
 SELECT o.source,o.external_id,o.current_observation,o.missing_count,
   b.canonical_url,b.fields,$4::jsonb - 'commercial' AS facts,$4::jsonb->'commercial' AS c
 FROM offers o JOIN offer_observations b ON b.id=o.current_observation
 WHERE o.source=$1 AND o.external_id=$2 AND o.current_observation=$3
   AND o.lifecycle='active' AND o.location IS NULL AND b.canonical_url=$5
), checked AS (
 SELECT page.*,
   CASE WHEN c->>'rule'='imot-commercial-v1' AND missing_count=0
     AND facts->>'rule'='imot-property-v3' AND facts->>'category'<>'unavailable'
     AND fields->>'property_type'=c->>'kind' AND fields->>'neighborhood'=c->>'district'
     AND fields->>'area_sqm'=c->>'area' AND fields->>'price_eur'=c->>'price'
     AND fields->>'currency'='EUR' AND fields->>'area_max_sqm' IS NULL
     AND NOT coalesce((fields->>'price_from')::boolean,false)
     AND ((source='imot' AND fields->>'transaction'='rent' AND fields->>'period'='month')
       OR (source='imot_sale' AND fields->>'transaction'='sale' AND fields->>'period'='total'))
     AND commercial_field_valid(c->'floor','floor') AND commercial_field_valid(c->'vat','vat')
   THEN jsonb_build_object('rule',c->>'rule','floor',c->'floor','vat',c->'vat') END AS note
 FROM page
), labelled AS (
 SELECT checked.*,CASE WHEN note IS NOT NULL AND facts->>'category'<>'conflict'
                          AND jsonb_typeof(c->'street_label')='string'
                          AND length(c->>'street_label')<=72
                          AND commercial_header_matches(c->>'street_label',canonical_url) THEN
   CASE WHEN lower(c->>'street_label') ~ '^ул[.] [1-9][0-9]{0,2}$'
     THEN jsonb_build_object('street_label',c->>'street_label','street_dataset',
         commercial_street_dataset(c->>'district',substring(c->>'street_label' FROM 5)))
     ELSE jsonb_build_object('street_label',c->>'street_label') END
   END AS street
 FROM checked
)
INSERT INTO listing_location_evidence AS e
   (source,external_id,observation_id,evidence,commercial_observation_id,commercial_checked_at,commercial)
 SELECT source,external_id,current_observation,
   -- A failed commercial binding cannot support a location or confirm
   -- the URL. A transport outage never reaches this write.
   CASE WHEN note IS NULL AND (c IS NOT NULL OR imot_commercial_offer(canonical_url,fields->>'property_type'))
      AND (facts->>'rule'='imot-property-v3' OR facts->>'category' IN ('building','address','point')
        OR facts ?| ARRAY['building','address','point'])
    THEN '{"rule":"imot-property-v3","category":"unavailable"}'::jsonb
    -- If a primary label was supplied for a registry claim, do not
    -- silently discard a failed URL or numeric-street check and let
    -- the more precise portion proceed on its own.
    WHEN facts->>'category' IN ('building','address','point') AND c ? 'street_label'
      AND NOT coalesce(commercial_street_valid(street),false)
    THEN facts || '{"category":"conflict","road_check":"unverified_heading"}'::jsonb
    ELSE facts END,
   CASE WHEN note IS NOT NULL THEN current_observation END,
   CASE WHEN note IS NOT NULL THEN now() END,
   note || CASE WHEN commercial_street_valid(street) THEN street ELSE '{}'::jsonb END
        || CASE WHEN commercial_attributes_valid(c->'attributes',c->'floor')
             AND coalesce(c#>>'{attributes,year}',c#>>'{attributes,commissioning,1}','0000')
                  <=to_char(now() AT TIME ZONE 'UTC','YYYY')
           THEN jsonb_build_object('attributes',c->'attributes') ELSE '{}'::jsonb END
 FROM labelled
 ON CONFLICT(source,external_id) DO UPDATE SET observation_id=excluded.observation_id,
   evidence=excluded.evidence,commercial=excluded.commercial,checked_at=now(),
   commercial_observation_id=excluded.commercial_observation_id,commercial_checked_at=excluded.commercial_checked_at
 WHERE e.observation_id<=excluded.observation_id
