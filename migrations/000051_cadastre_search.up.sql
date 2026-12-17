-- Token search for published property addresses. Keep digit suffixes
-- (12 and 12А) distinct and normalize separators used in block names.
CREATE FUNCTION cadastre_words(address text) RETURNS text
LANGUAGE SQL IMMUTABLE STRICT PARALLEL SAFE AS $$
 SELECT regexp_replace(
   regexp_replace(regexp_replace(lower(address),'\mулица\M','ул','g'),
                  '\mбулевард\M','бул','g'),
   '[^[:alnum:]]+', ' ', 'g')
$$;
CREATE INDEX cadastre_building_words ON cadastre_buildings
 USING gin(to_tsvector('simple',cadastre_words(address)));
