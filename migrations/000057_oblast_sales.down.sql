-- Never orphan scan history during rollback.
DELETE FROM sources s
 WHERE source IN ('address_oblast_sale','bgproperties_oblast_sale','home2u_oblast_sale','imoti_oblast_sale','imot_oblast_sale')
   AND NOT EXISTS (SELECT 1 FROM ingestion_runs r WHERE r.source=s.source);
