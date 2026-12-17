ALTER TABLE cadastre_units DROP COLUMN shapes, DROP COLUMN address, DROP COLUMN purpose,
    DROP CONSTRAINT cadastre_units_kind_check,
    ADD CONSTRAINT cadastre_units_kind_check CHECK (kind IN ('apartment','retail'));
ALTER TABLE cadastre_buildings DROP COLUMN purpose, DROP COLUMN floors;
