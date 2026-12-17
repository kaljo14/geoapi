ALTER TABLE cadastre_buildings ADD COLUMN floors integer, ADD COLUMN purpose text;
ALTER TABLE cadastre_units DROP CONSTRAINT cadastre_units_kind_check,
    ADD CONSTRAINT cadastre_units_kind_check CHECK (kind IN ('apartment','retail','other')),
    ADD COLUMN purpose text, ADD COLUMN address text, ADD COLUMN shapes jsonb;
