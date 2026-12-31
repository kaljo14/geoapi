-- Same visit and observation as the location check, deliberately OUTSIDE
-- evidence: lease annotations must not change an approved point's hash.
CREATE FUNCTION commercial_field_valid(field jsonb, kind text) RETURNS boolean
LANGUAGE sql IMMUTABLE AS $$
  SELECT CASE WHEN jsonb_typeof(field) IS DISTINCT FROM 'object' THEN false
    WHEN field->>'status' IN ('absent','ambiguous','conflict','unparsed')
      THEN field - 'status' = '{}'::jsonb
    WHEN field->>'status' IN ('structured','text') THEN coalesce(
      field - ARRAY['status','value'] = '{}'::jsonb AND
      CASE kind
       WHEN 'floor' THEN jsonb_typeof(field->'value')='number' AND field->>'value' ~ '^-?[0-9]{1,2}$'
       WHEN 'vat' THEN field->>'value' IN ('included','excluded','not_charged')
       ELSE false END, false)
    ELSE false END
$$;

-- Older gallery workers update evidence, observation_id and checked_at
-- alone. Retain the actual commercial check's identity and clock so an
-- old writer cannot silently carry annotations to a later check.
ALTER TABLE listing_location_evidence
 ADD COLUMN commercial_observation_id bigint,
 ADD COLUMN commercial_checked_at timestamptz,
 ADD COLUMN commercial jsonb
 CHECK (commercial IS NULL OR coalesce((
    commercial_observation_id IS NOT NULL AND commercial_checked_at IS NOT NULL AND
    jsonb_typeof(commercial)='object' AND commercial ?& ARRAY['rule','floor','vat']
    AND commercial - ARRAY['rule','floor','vat'] = '{}'::jsonb
    AND commercial->>'rule'='imot-commercial-v1'
    AND commercial_field_valid(commercial->'floor','floor')
    AND commercial_field_valid(commercial->'vat','vat')
 ), false));

-- Source values always win. On disagreement expose only a conflict flag.
-- A stale or missed observation must not inherit any detail fields.
CREATE VIEW current_commercial_evidence AS
 SELECT o.source, o.external_id, e.observation_id,
   jsonb_build_object(
     'source','imot_detail','rule',e.commercial->>'rule','checked_at',e.checked_at,
     'observation_id',e.observation_id::text,'review_only',true,
     'floor', CASE WHEN b.fields->>'floor' IS NOT NULL AND e.commercial->'floor' ? 'value'
                    AND b.fields->'floor' IS DISTINCT FROM e.commercial->'floor'->'value'
                   THEN '{"status":"conflict"}'::jsonb ELSE e.commercial->'floor' END,
     'vat', CASE WHEN b.fields->>'vat' IN ('included','excluded') AND e.commercial->'vat' ? 'value'
                    AND b.fields->'vat' IS DISTINCT FROM e.commercial->'vat'->'value'
                   THEN '{"status":"conflict"}'::jsonb ELSE e.commercial->'vat' END
   ) AS detail
 FROM offers o JOIN offer_observations b ON b.id=o.current_observation
 JOIN listing_location_evidence e ON
    (e.source,e.external_id,e.observation_id)=(o.source,o.external_id,o.current_observation)
 WHERE o.lifecycle='active' AND o.missing_count=0 AND o.location IS NULL
   AND o.source IN ('imot','imot_sale') AND e.commercial IS NOT NULL
   AND e.evidence->>'rule'='imot-property-v3' AND e.evidence->>'category'<>'unavailable'
   AND (e.commercial_observation_id,e.commercial_checked_at)=(e.observation_id,e.checked_at)
   AND e.checked_at BETWEEN now()-interval '7 days' AND now()
   AND o.last_seen BETWEEN now()-interval '7 days' AND now();
