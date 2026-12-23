UPDATE offer_galleries g SET image_urls = (
    SELECT jsonb_agg(g.image_prefix || suffix ORDER BY pos)
    FROM jsonb_array_elements_text(g.image_urls) WITH ORDINALITY AS u(suffix,pos)
) WHERE image_prefix IS NOT NULL;
ALTER TABLE offer_galleries DROP COLUMN image_prefix;
