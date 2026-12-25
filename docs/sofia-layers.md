# Sofia data releases

The December 2026 change is an upgrade from schema 65. Keep the frontend and tile server on the previous release until the API and new data have been verified. This is separate from the independent collector jobs.

## Deployment gates

1. Confirm a tested backup. Run the new GeoPulse image with its normal migrations. Schema 66 adds surface transit snapshots, 67 adds the 2021 grid and current parking geometry, 68 archives existing neighborhood features and 69 adds versioned OpenStreetMap points. Historical research tables remain in the database.
2. Keep METRO_REFRESH=1 on the backend. It enables the [scheduled service publication](../cmd/metro/README.md) and a daily check for a due boundary review. On a new deployment, both run asynchronously. Check the first successful publications before switching the tile service. A changed SofiaPlan source requires a review. A failed transfer or tile preview leaves the prior publication intact. Alert on the log messages for a refused or overdue neighborhood review.
3. Check these values on this release. The service date should be today in Europe/Sofia. The latest approved neighborhood digest starts with 6bdddfb0 and is checked within 90 days. Expect 305 named polygons, zero placeholder names, 2,002 grid cells, 35 parking polygons and 45,728 POI nodes. The surface counts can vary with the service day.

```sql
SELECT d.service_date, d.retrieved_at, d.sha256
FROM surface_snapshots d JOIN surface_publication p ON p.active=d.id;
SELECT revision, checked_at FROM map_boundary_publications ORDER BY checked_at DESC;
SELECT count(*), count(*) FILTER (WHERE label='---') FROM sofiaplan_neighborhoods_tiles;
SELECT (SELECT count(*) FROM sofia_census_2021) AS census,
       (SELECT count(*) FROM parking_current) AS parking,
       (SELECT count(*) FROM sofia_pois_20261219) AS points;
```

4. Roll Martin to the reviewed explicit catalogue. Turn off automatic publication. A pod replacement clears the in-memory cache. Check the catalogue, then fetch z12/x2313/y1509 for all three new or updated tile layers. Verify HTTP 404 for both the address census and historical property prices. Retain the block on address data during recovery.
5. Roll out the frontend. Check current metro, scheduled surface stops, asking prices, retail comparisons, and saved links with a signed-in account. Monitor application memory, failed refreshes, database load and scan lag during the first simultaneous collector window.

## Scope and reproducibility

* City sale and rental handlers accept view=asking-map with type and vat. One read snapshot covers the collector state and eligible offers. An hour of grace follows the scheduled start. A portal must have a successful complete scan, and the ad must still be present on that scan. Per-area percentiles require at least ten qualifying ads. Overdue, missing, filtered and small samples do not become zero-price areas. The observation clock and row changes participate in cache invalidation. Check cold and warm runs with TestAskingMapProfile on a disposable snapshot and ASKING_MAP_PROFILE_AT fixed to the replay date.
* [SofiaPlan 297](https://api.sofiaplan.bg/datasets/297) describes the 2019 edition. Review new names, geometry, district matches and report aliases before updating the approved hash. Keep the layer catalogue and cache revision aligned. Use BOUNDARY_TEST_DATABASE_URL on a disposable PostGIS server and BOUNDARY_FIXTURE pointing to the original GeoJSON to run TestBoundaryPublication. It checks success, incomplete imports, a failed preview and rollback inside one isolated schema.
* [Eurostat GISCO 2021 V3](https://gisco-services.ec.europa.eu/census/2021/Eurostat_Census-GRID_2021_V3.zip) supplies ESTAT_Census_2021_V3.csv. © European Union 2026. Preserve the source digest, attribution and notices of cropping, field selection and reprojection. Source EPSG 3035 cell centers are clipped to 23.10–23.65 E and 42.50–42.90 N. Unallocated population is excluded. Suppressed totals are unknown. Site reports assume even density within cells and withhold the 500 m estimate on missing coverage or overlaps.
* Parking geometry comes from the same reviewed frontend snapshot. Only the current color contributes. Republish through a new migration when boundaries change. The result is a zone at a pin on the vintage date. Day-specific charging rules are shown on the map.
* [Sofia OpenStreetMap](https://download.bbbike.org/osm/bbbike/Sofia/) nodes are a dated extract on 19 December 2026. © OpenStreetMap contributors, [ODbL](https://www.openstreetmap.org/copyright). The generator records the input digest, applied filters, grouping and bounds. Keep the derived database under the same license.

Rebuild in an isolated checkout with Python, pyproj and osmium installed. Use a new migration and distinct versioned source for later releases. Never rewrite a deployed migration.

```sh
python3 tools/sofia_context.py /path/to/ESTAT_Census_2021_V3.csv ../my-map/src/data/parking/areas.ts
python3 tools/sofia_pois.py /path/to/sofia.osm.pbf --check
go test ./...
go vet ./...
```

## Recovery

Roll back the affected client or server image first. Leave the additive migrations in place until the previous release is stable. A failed boundary review requires no data restoration. If the published edition itself is wrong, stop the reviewer, archive the current revision, then use the saved before-68 features in a disposable copy to rehearse recovery. Keep the old image active until the replacement passes the same counts, center-point and real tile checks. For scheduled service, use the separate publication pointer in the metro runbook. Do not mix the surface and metro rollback commands.
