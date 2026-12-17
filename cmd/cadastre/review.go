package main

import (
	"context"
	"errors"
	"io"

	"github.com/jackc/pgx/v5"
)

// Every portal pin in the current ingestion model is approximate. This report
// includes up to five nearby buildings per offer and makes no association writes.
const candidateReport = `COPY (
SELECT m.resolution->>'version' dataset_id, o.source,o.external_id,obs.canonical_url,obs.quality,obs.geo_source,
       obs.fields->>'neighborhood' neighborhood,obs.fields->>'property_type' property_type,
       obs.fields->>'floor' floor,obs.fields->>'area_sqm' listing_area_sqm,obs.fields->>'area_max_sqm' maximum_sqm,
       m.resolution->>'status' status,m.resolution->>'shared' shared_pin,
       m.resolution->>'building_id' confirmed_building,m.resolution->>'unit_id' confirmed_unit,
       jsonb_array_length(m.resolution->'candidates') candidate_count,
       item->>'building_id' candidate_building,item->>'address' address,item->>'covers' covers_pin,
       item->>'distance' distance_metres,
       (SELECT string_agg(u.unit_id||' · '||coalesce(u.purpose,u.kind)||' · '||round(u.area,2)||' m²', '; ' ORDER BY u.unit_id)
          FROM cadastre_units u WHERE u.dataset_id=m.resolution->>'version' AND u.building_id=item->>'building_id'
          AND obs.fields->>'area_max_sqm' IS NULL
          AND abs(u.area-(obs.fields->>'area_sqm')::numeric)<=u.area*0.03) AS area_hints_only
FROM rental_map m JOIN offers o USING(source,external_id)
JOIN offer_observations obs ON obs.id=o.current_observation
LEFT JOIN LATERAL jsonb_array_elements(m.resolution->'candidates') WITH ORDINALITY AS c(item,n) ON n<=5
ORDER BY o.source,o.external_id,n
) TO STDOUT WITH (FORMAT CSV, HEADER)`

func writeReview(ctx context.Context, conn *pgx.Conn, output io.Writer) error {
	return pgx.BeginTxFunc(ctx, conn, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		var version string
		if err := tx.QueryRow(ctx, "SELECT dataset_id FROM cadastre_current").Scan(&version); err != nil {
			if err == pgx.ErrNoRows {
				return errors.New("no active cadastre dataset")
			}
			return err
		}
		_, err := conn.PgConn().CopyTo(ctx, output, candidateReport)
		return err
	})
}
