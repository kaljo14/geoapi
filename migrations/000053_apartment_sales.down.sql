DROP VIEW sale_history;
-- Preserve observed sales and their event history on rollback.
DELETE FROM sources s WHERE source IN ('address_sale','bgproperties_sale','home2u_sale')
 AND NOT EXISTS (SELECT FROM ingestion_runs r WHERE r.source=s.source);
