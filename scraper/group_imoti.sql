-- Run with psql after comparing both detail pages. Never reassign a reviewed group.
\set ON_ERROR_STOP on
WITH candidates AS MATERIALIZED (
    SELECT source,external_id
    FROM offers
    WHERE lifecycle='active' AND property_group IS NULL
      AND ((source=:'imoti_source' AND external_id=:'imoti_id')
        OR (source=:'other_source' AND external_id=:'other_id'))
      AND (source IN ('imoti','imoti_sale','imot','imot_sale','address','address_sale','home2u','home2u_sale','bgproperties','bgproperties_sale'))
      AND :'imoti_source' IN ('imoti','imoti_sale','imot','imot_sale')
      AND (right(:'imoti_source',5)='_sale')=(right(:'other_source',5)='_sale')
    ORDER BY source,external_id FOR UPDATE
), confirmed AS MATERIALIZED (
    SELECT gen_random_uuid() AS id FROM candidates HAVING count(*)=2
)
UPDATE offers o SET property_group=confirmed.id
FROM candidates c CROSS JOIN confirmed
WHERE (o.source,o.external_id)=(c.source,c.external_id)
RETURNING o.source,o.external_id,o.property_group;
