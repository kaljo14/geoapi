-- Same visit and observation as the location check. Lease annotations
-- never enter an approved point's hash. A competing street is spatial
-- evidence, so it must invalidate a location decision as well.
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

-- A small closed vocabulary. A count of storeys is valid only when
-- it came from the same labelled field as the level of the unit.
CREATE FUNCTION commercial_attributes_valid(fields jsonb, level jsonb) RETURNS boolean
LANGUAGE sql IMMUTABLE STRICT AS $$
 SELECT CASE WHEN jsonb_typeof(fields)<>'object' THEN false ELSE coalesce(fields <> '{}'::jsonb AND
   fields - ARRAY['storeys','gas','tec','construction','year','commissioning']='{}'::jsonb AND
   (NOT fields ? 'gas' OR jsonb_typeof(fields->'gas')='boolean') AND
   (NOT fields ? 'tec' OR fields->>'tec' IN ('yes','no','local')) AND
   (NOT fields ? 'construction' OR fields->>'construction' IN ('brick','panel','epk','pk','timber','metal')) AND
   (NOT fields ? 'year' OR jsonb_typeof(fields->'year')='number' AND fields->>'year' ~ '^(18|19|20)[0-9]{2}$') AND
   (NOT fields ? 'commissioning' OR (
      fields ? 'construction' AND NOT fields ? 'year'
      AND fields->>'commissioning' ~ '^\[(18|19|20)[0-9]{2}, (18|19|20)[0-9]{2}\]$'
      AND jsonb_typeof(fields->'commissioning')='array'
      AND fields#>>'{commissioning,0}'<=fields#>>'{commissioning,1}')) AND
   (NOT fields ? 'storeys' OR CASE WHEN jsonb_typeof(fields->'storeys')='number'
      AND fields->>'storeys' ~ '^[1-9][0-9]?$' AND level->>'status'='structured'
      AND commercial_field_valid(level,'floor')
      THEN (fields->>'storeys')::int >= (level->>'value')::int ELSE false END),false) END
$$;

-- A slug such as ul-328 alone could be a house number. For a numbered
-- street explicitly named on the property page, require two *different*
-- registered house numbers on that road in one unambiguous district.
-- Called at collection time only. Never return an address or geometry.
CREATE FUNCTION commercial_street_dataset(district text, num text) RETURNS text
LANGUAGE sql STABLE STRICT AS $$
 WITH district_shapes AS MATERIALIZED (
   SELECT geom FROM sofiaplan_neighborhoods
   WHERE location_district(properties->>'kvname')=location_district(district)
 ), buildings AS (
   -- Tokenization would also turn a single street called "325-1" into
   -- 'ул 325 1'. Require the literal separator before counting a house.
   SELECT b.dataset_id,regexp_match(lower(b.address),
     '(?:^|, *)ул[.] +(?:"([1-9][0-9]{0,2})"|([1-9][0-9]{0,2})) *№ *([1-9][0-9]{0,3})[а-я]? *$') AS parts
   FROM cadastre_current c JOIN cadastre_buildings b USING(dataset_id)
   JOIN district_shapes n ON ST_Covers(n.geom,b.geom)
   WHERE (SELECT count(*) FROM district_shapes)=1 AND num ~ '^[1-9][0-9]{0,2}$'
     AND b.building_id LIKE '68134.%'
     AND b.purpose NOT IN ('Гараж','Постройка на допълващото застрояване','Сграда за енергопроизводство')
     AND to_tsvector('simple',cadastre_words(b.address)) @@ plainto_tsquery('simple','ул '||num)
 )
 SELECT dataset_id FROM buildings
 WHERE coalesce(parts[1],parts[2])=num
 GROUP BY dataset_id HAVING count(DISTINCT parts[3])>=2
$$;

CREATE FUNCTION commercial_street_valid(note jsonb) RETURNS boolean
LANGUAGE sql IMMUTABLE STRICT AS $$
 SELECT CASE WHEN NOT (note ? 'street_label') THEN NOT (note ? 'street_dataset')
  WHEN jsonb_typeof(note->'street_label')<>'string' THEN false
  WHEN lower(note->>'street_label') ~ '^ул[.] [1-9][0-9]{0,2}$'
    THEN jsonb_typeof(note->'street_dataset')='string' AND length(note->>'street_dataset')>0
  ELSE NOT (note ? 'street_dataset') AND
    (lower(note->>'street_label') ~ '^(ул|бул|пл)[.] [а-я][а-я .-]{1,61}( i{1,3}| iv)?$'
     OR lower(note->>'street_label') IN ('ул. 8-ми декември','ул. 6-ти септември','ул. 11-ти август'))
 END
$$;

-- Only forward transliteration of the complete supplied label. Do not
-- turn a Latin URL back into a guessed Bulgarian street.
CREATE FUNCTION commercial_header_matches(label text, url text) RETURNS boolean
LANGUAGE sql IMMUTABLE STRICT AS $$
 WITH spelling AS (
   SELECT trim(both '-' FROM regexp_replace(string_agg(
      CASE ch WHEN 'ж' THEN 'zh' WHEN 'ц' THEN 'ts' WHEN 'ч' THEN 'ch' WHEN 'ш' THEN 'sh'
        WHEN 'щ' THEN 'sht' WHEN 'ю' THEN 'yu' WHEN 'я' THEN 'ya'
        ELSE translate(ch,'абвгдезийклмнопрстуфхъь','abvgdeziyklmnoprstufhay') END,
      '' ORDER BY pos),'[^a-z0-9]+','-','g')) AS slug
   FROM string_to_table(lower(label),NULL) WITH ORDINALITY AS letters(ch,pos)
 )
 SELECT right(url,length(slug)+1)='-'||slug
    AND slug ~ '^(ul|bul|pl)-[a-z0-9]+(-[a-z0-9]+)*$'
    AND slug !~ '^(ul|bul|pl)-(.+-)?(ul|bul|pl|bl|blok|vh|vhod|etazh|nomer|ofis|do|sreshtu|ili)(-|$)'
    AND slug !~ '-(metro|agent|agenc|telefon|posochen|parkiran|kontakt|nyama|neizvest|neposoch|zapitvan|dogovaryan|informatsi|utochnyav|skrit|anonim|posrednik|broker|naemodatel|ogled)[a-z]*(-|$)'
 FROM spelling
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
    AND commercial - ARRAY['rule','floor','vat','street_label','street_dataset','attributes'] = '{}'::jsonb
    AND commercial->>'rule'='imot-commercial-v1'
    AND commercial_field_valid(commercial->'floor','floor')
    AND commercial_field_valid(commercial->'vat','vat')
    AND (NOT commercial ? 'attributes'
         OR commercial_attributes_valid(commercial->'attributes',commercial->'floor') AND
            coalesce(commercial#>>'{attributes,year}',commercial#>>'{attributes,commissioning,1}','0000')
                <=to_char(commercial_checked_at AT TIME ZONE 'UTC','YYYY'))
    AND commercial_street_valid(commercial)
 ), false));

-- A street name without the right type is insufficient. Compare only
-- explicit addresses, without ever creating an address from a heading.
CREATE FUNCTION commercial_road_check(heading text, property_address text) RETURNS text
LANGUAGE sql IMMUTABLE AS $$
 WITH names AS (
   SELECT location_street(heading) AS claim,
          location_street(split_part(property_address,'№',1)) AS registered
 )
 SELECT CASE
   WHEN heading IS NULL THEN 'no_heading'
   WHEN property_address IS NULL OR property_address !~ '^[^№]+№ *[0-9]+[а-яА-Яa-zA-Z]? *$'
        OR registered !~ '^(ул|бул|пл) .+' OR claim !~ '^(ул|бул|пл) .+' THEN 'unresolved'
   WHEN claim=registered THEN 'aligned'
   WHEN regexp_replace(claim,'^[^ ]+ ','')=regexp_replace(registered,'^[^ ]+ ','') THEN 'type_conflict'
   ELSE 'name_conflict' END
 FROM names
$$;

-- Run at write time only. Migration 61 checks this payload for both
-- approval and display. A conflicting refresh changes the fingerprint,
-- blocks old approvals and prevents a new approval on the same check.
CREATE FUNCTION guard_commercial_location() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE heading text := NEW.commercial->>'street_label';
        resolved text;
        edition text;
        address_check text;
BEGIN
 IF heading IS NULL OR NEW.evidence->>'rule' IS DISTINCT FROM 'imot-property-v3'
   OR NEW.evidence->>'category' NOT IN ('building','address')
   OR (NEW.observation_id,NEW.checked_at) IS DISTINCT FROM
      (NEW.commercial_observation_id,NEW.commercial_checked_at) THEN
   RETURN NEW;
 END IF;
 IF NEW.evidence ? 'building' THEN
    SELECT c.dataset_id,commercial_road_check(heading,b.address) INTO edition,resolved
    FROM cadastre_current c JOIN cadastre_buildings b USING(dataset_id)
    WHERE b.building_id=NEW.evidence->>'building';
    resolved := coalesce(resolved,'unresolved');
 END IF;
 IF NEW.evidence ? 'address' THEN
    address_check := commercial_road_check(heading,NEW.evidence->>'address');
    IF resolved IS NULL OR resolved='aligned' THEN resolved := address_check; END IF;
 END IF;
 IF resolved IS NULL THEN RETURN NEW; END IF;
 NEW.evidence := NEW.evidence || jsonb_strip_nulls(jsonb_build_object(
    'property_road',heading,'road_check',resolved,'road_dataset',edition));
 IF resolved<>'aligned' THEN
   NEW.evidence := NEW.evidence || '{"category":"conflict"}'::jsonb;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER check_commercial_location BEFORE INSERT OR UPDATE OF evidence,commercial
 ON listing_location_evidence FOR EACH ROW EXECUTE FUNCTION guard_commercial_location();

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
   ) || CASE WHEN e.evidence->>'category'<>'conflict' AND e.commercial ? 'street_label' AND
      (NOT e.commercial ? 'street_dataset' OR
       e.commercial->>'street_dataset'=(SELECT dataset_id FROM cadastre_current))
     THEN e.commercial - ARRAY['floor','vat','rule','attributes'] ELSE '{}'::jsonb END
     || CASE WHEN e.commercial ? 'attributes' THEN jsonb_build_object('attributes',
          CASE WHEN b.fields->>'floor' IS NOT NULL AND b.fields->'floor' IS DISTINCT FROM e.commercial#>'{floor,value}'
               THEN (e.commercial->'attributes')-'storeys' ELSE e.commercial->'attributes' END)
        ELSE '{}'::jsonb END AS detail
 FROM offers o JOIN offer_observations b ON b.id=o.current_observation
 JOIN listing_location_evidence e ON
    (e.source,e.external_id,e.observation_id)=(o.source,o.external_id,o.current_observation)
 WHERE o.lifecycle='active' AND o.missing_count=0 AND o.location IS NULL
   AND o.source IN ('imot','imot_sale') AND e.commercial IS NOT NULL
   AND e.evidence->>'rule'='imot-property-v3' AND e.evidence->>'category'<>'unavailable'
   AND (e.commercial_observation_id,e.commercial_checked_at)=(e.observation_id,e.checked_at)
   AND e.checked_at BETWEEN now()-interval '7 days' AND now()
   AND o.last_seen BETWEEN now()-interval '7 days' AND now();
