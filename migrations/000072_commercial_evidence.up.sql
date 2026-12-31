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
     AND b.address !~* '\m(ул|улица|бул|булевард|пл|площад)([.]|\s)[^№]*,'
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
        OR property_address ~* '\m(ул|улица|бул|булевард|пл|площад)([.]|\s)[^№]*,'
        OR property_address ~* '\m(ул|улица|бул|булевард|пл|площад)([.]|\s)[^№]*\m(ул|улица|бул|булевард|пл|площад)([.]|\s)'
        OR registered !~ '^(ул|бул|пл) .+' OR claim !~ '^(ул|бул|пл) .+' THEN 'unresolved'
   WHEN claim=registered THEN 'aligned'
   WHEN regexp_replace(claim,'^[^ ]+ ','')=regexp_replace(registered,'^[^ ]+ ','') THEN 'type_conflict'
   ELSE 'name_conflict' END
 FROM names
$$;

-- Recognise the raw Imot commercial categories even if an old URL has
-- no usable suffix. Use the same gate on upgrade and on later visits.
CREATE FUNCTION imot_commercial_offer(url text, kind text) RETURNS boolean
LANGUAGE sql IMMUTABLE AS $$
 SELECT coalesce(url ~ '-(magazin|ofis|sklad|zavedenie|promishleno-pomeshtenie|hotel|biznes-imot)-grad-sofiya(-|$)',false)
 OR coalesce(kind IN (
   'Магазин','Офис','Заведение','Склад','Пром. помещение','Хотел',
   'Търговски комплекс','Фабрика/завод','Автомивка','Автосервиз','Бензиностанция/газстанция',
   'Аптека','Клиника','Лекарски кабинет','Стоматологичен кабинет','Банков офис','Детски център',
   'Дом за възрастни хора','Фитнес зала','Фризьорски/козметичен салон','Спа/соларно студио',
   'Фотографско студио','Ферма','Соларен парк',
   'Търговско помещение','Цех/Склад','Офис Сграда/Търговски център','Shop','Office',
   'Offices','Commercial building','Bar & Restaurant','Workshop / warehouse'),false)
$$;

-- Leave the claim and observation intact for comparison. Changing its
-- status and evidence hash prevents a previously unbound point from
-- remaining eligible for approval or display after the upgrade.
UPDATE listing_location_evidence e SET evidence=e.evidence || jsonb_build_object(
 'prior_category',e.evidence->'category','category','conflict','road_check','legacy_hold')
FROM offer_observations b
WHERE b.id=e.observation_id AND e.evidence->>'category' IN ('building','address','point')
  AND imot_commercial_offer(b.canonical_url,b.fields->>'property_type');

-- Run at write time only. Migration 61 checks this payload for both
-- approval and display. A conflicting refresh changes the fingerprint,
-- blocks old approvals and prevents a new approval on the same check.
CREATE FUNCTION guard_commercial_location() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE heading text := coalesce(NEW.commercial->>'street_label', NEW.evidence->>'property_road');
        resolved text;
        edition text;
        supplied text := NEW.evidence->>'address';
        registered text;
        claim text;
BEGIN
 IF NEW.evidence->>'category' IN ('building','address','point')
   AND (NEW.commercial IS NULL OR NEW.evidence->>'rule' IS DISTINCT FROM 'imot-property-v3'
        OR NEW.evidence ? 'point' OR NEW.evidence->>'category'='point'
        OR (NEW.observation_id,NEW.checked_at) IS DISTINCT FROM
           (NEW.commercial_observation_id,NEW.commercial_checked_at))
   AND EXISTS(SELECT FROM offer_observations b WHERE b.id=NEW.observation_id
              AND imot_commercial_offer(b.canonical_url,b.fields->>'property_type')) THEN
   NEW.evidence := NEW.evidence || jsonb_build_object('prior_category',NEW.evidence->'category',
      'category','conflict','road_check','legacy_hold');
   RETURN NEW;
 END IF;
 IF NEW.evidence ? 'review_road' THEN
   -- A readable heading without a street in the URL can veto a registry
   -- claim. Never copy it to the commercial note or expose it as a hint.
   IF NEW.commercial IS NULL OR NOT coalesce(commercial_street_valid(
        jsonb_build_object('street_label',NEW.evidence->'review_road')),false)
      OR (heading IS NOT NULL AND heading<>NEW.evidence->>'review_road')
      OR (NEW.observation_id,NEW.checked_at) IS DISTINCT FROM
         (NEW.commercial_observation_id,NEW.commercial_checked_at) THEN
     NEW.evidence := (NEW.evidence-'review_road') || '{"category":"conflict","road_check":"unresolved"}'::jsonb;
     RETURN NEW;
   END IF;
   heading := NEW.evidence->>'review_road';
   NEW.evidence := NEW.evidence-'review_road';
 END IF;
 IF NEW.commercial IS NULL OR NEW.evidence->>'rule' IS DISTINCT FROM 'imot-property-v3'
   OR NEW.evidence->>'category' NOT IN ('building','address')
   OR NOT NEW.evidence ?| ARRAY['building','address']
   OR (NEW.observation_id,NEW.checked_at) IS DISTINCT FROM
      (NEW.commercial_observation_id,NEW.commercial_checked_at) THEN
   RETURN NEW;
 END IF;
 -- Serialize the small subset of registered claims against an edition
 -- switch. The switch invalidates old checks below, including on rollback
 -- to an older edition. Never reuse an earlier visit's street.
 SELECT dataset_id INTO edition FROM cadastre_current FOR SHARE;
 -- A numbered address can replace the heading. Check that the *whole*
 -- registered address is singular even if the old suffix lookup matches.
 -- The numbered claim stays in private evidence, never in the label.
 claim := coalesce(heading,trim(split_part(supplied,'№',1)));
 IF NEW.evidence ? 'building' THEN
    SELECT b.address INTO registered
    FROM cadastre_buildings b
    WHERE b.dataset_id=edition AND b.building_id=NEW.evidence->>'building';
 ELSIF supplied IS NOT NULL THEN
    SELECT min(a.address) INTO registered FROM (
      SELECT b.address FROM cadastre_buildings b
      WHERE b.dataset_id=edition
        AND to_tsvector('simple',cadastre_words(b.address)) @@ plainto_tsquery('simple',cadastre_words(supplied))
        AND location_street(b.address)=location_street(supplied)
      LIMIT 2
    ) a HAVING count(*)=1;
 END IF;
 resolved := commercial_road_check(claim,registered);
 IF supplied IS NOT NULL AND resolved='aligned' THEN
    resolved := commercial_road_check(claim,supplied);
    IF resolved='aligned' AND location_street(registered) IS DISTINCT FROM location_street(supplied) THEN
        resolved := 'number_conflict';
    END IF;
 END IF;
 IF edition IS NULL OR (NEW.commercial ? 'street_dataset' AND
      NEW.commercial->>'street_dataset' IS DISTINCT FROM edition) THEN
    resolved := 'unresolved';
 END IF;
 NEW.evidence := NEW.evidence || jsonb_strip_nulls(jsonb_build_object(
    'property_road',heading,'road_check',resolved,'road_dataset',edition));
 IF resolved NOT IN ('aligned','no_heading') THEN
   NEW.evidence := NEW.evidence || '{"category":"conflict"}'::jsonb;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER check_commercial_location BEFORE INSERT OR UPDATE OF evidence,commercial
 ON listing_location_evidence FOR EACH ROW EXECUTE FUNCTION guard_commercial_location();

-- A source can omit the heading on a later visit. A legacy writer can
-- replace the entire evidence object. Neither clears a known road hold.
-- Repeating an earlier, valid payload after a conflict must also require
-- a new human review. Keep a monotonic revision in migration 61's hashed
-- spatial evidence. A lease-only edit never advances it.
CREATE FUNCTION preserve_road_review() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE revision bigint;
BEGIN
 IF OLD.observation_id<>NEW.observation_id OR NOT OLD.evidence ?| ARRAY['road_check','road_revision'] THEN
   RETURN NEW;
 END IF;
 -- An ID with no street is still subject to the edition check and to
 -- re-review on a new visit. It cannot clear a prior street dispute.
 IF OLD.evidence->>'road_check' NOT IN ('no_heading','id_expired','legacy_hold')
    AND coalesce(NEW.evidence->>'road_check','no_heading') IN ('no_heading','legacy_hold') THEN
   NEW.evidence := NEW.evidence || '{"category":"conflict","road_check":"needs_recheck"}'::jsonb;
 END IF;
 revision := coalesce((OLD.evidence->>'road_revision')::bigint,0);
 NEW.evidence := NEW.evidence - 'road_revision';
 IF NEW.evidence IS DISTINCT FROM (OLD.evidence - 'road_revision') THEN
   revision := revision + 1;
 END IF;
 IF revision>0 THEN
   NEW.evidence := NEW.evidence || jsonb_build_object('road_revision',revision);
 END IF;
 RETURN NEW;
END $$;
-- PostgreSQL runs same-kind triggers in name order. Check first, then
-- compare the resulting spatial decision to the prior one on this row.
CREATE TRIGGER preserve_road_review BEFORE UPDATE OF evidence,commercial
 ON listing_location_evidence FOR EACH ROW EXECUTE FUNCTION preserve_road_review();

CREATE FUNCTION expire_road_reviews() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='UPDATE' AND NEW.dataset_id IS NOT DISTINCT FROM OLD.dataset_id THEN
   RETURN NULL;
 END IF;
 UPDATE listing_location_evidence
 SET evidence=evidence || jsonb_build_object('category','conflict','road_check',
     CASE WHEN evidence->>'road_check'='no_heading' THEN 'id_expired' ELSE 'edition_changed' END)
 WHERE evidence->>'road_check' IN ('aligned','no_heading')
   AND evidence->>'road_dataset' IS DISTINCT FROM NEW.dataset_id;
 RETURN NULL;
END $$;
CREATE TRIGGER expire_road_reviews AFTER INSERT OR UPDATE OF dataset_id OR DELETE
 ON cadastre_current FOR EACH ROW EXECUTE FUNCTION expire_road_reviews();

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
