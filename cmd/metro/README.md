# Scheduled surface transport in Sofia

The surface layer comes from [Sofia Traffic's static GTFS](https://gtfs.sofiatraffic.bg/api/v1/static). A platform is visible only when an active trip calls there on the Sofia service date. Calendar exceptions take precedence over weekly schedules. The map shows scheduled service and minimum transfer times. It has no real-time arrival or cancellation information.

## Rollout

Apply the normal migrations through 70 for hourly surface service and through 71 for the site comparison's mapped destinations. Migration 66 introduced the surface publication pointer. Migration 70 adds snapshot-specific pickup records. With a database and `METRO_REFRESH=1`, the backend checks on startup and at minute 13 every hour. Set this on the existing backend. No separate job is necessary.

A PostgreSQL advisory lock limits scheduled work to one backend across restarts. Two or more active property collectors started within the last 95 minutes defer the check by five minutes. The worker downloads one ZIP and processes due networks sequentially. Each network advances once per Sofia day after validation, independently of the other. The CLI runs outside the scheduler lock, so avoid manual imports during scheduled work.

`GET /api/metro/surface` returns 503 until the first successful publication. After that it serves the last valid revision, including when a refresh fails. Verify that `service_date` matches today's date in Europe/Sofia. The web app labels earlier service as outdated. A response includes the feed version, coverage dates, retrieval time, archive SHA-256, platform records, ordered route patterns and shapes. Stops are keyed by GTFS stop ID. A public stop code or route number may identify several modes. The matching PostGIS points for site reports are in `surface_stops` where `snapshot_id = (SELECT active FROM surface_publication)`.

## Scheduled pickups by hour

The source is ЦГМ / Столична община. The [municipality's mobility terms](https://www.sofia.bg/en/transport-data) list CC BY 4.0 for open mobility data, while the [city catalogue](https://urbandata.sofia.bg/de/dataset/?license_id=cc-by-sa) lists static GTFS under CC BY-SA. Confirm the applicable terms for the [operator feed](https://sofiatraffic.bg/en/info-center/gtfs-danni) before distribution. The following calculations use the published timetable.

* Each platform's `departures` maps route IDs to arrays of distinct trip counts. Indices run from zero to `service_hours - 1`. The time is the scheduled departure in Europe/Sofia. Hour 24 means midnight on the following calendar day, still part of the selected service day. No previous-day trips are carried in. The importer supports hours 0–47 and rejects malformed boarding times or frequency-based feeds.
* Blank or zero `pickup_type` permits ordinary boarding. The final call is excluded even when the flag is blank. A repeated platform counts once per trip per hour. A platform with only final calls has an empty object. The map shows zero there and keeps the full route available.
* The 500 m site query groups `surface_pickups` by service hour and counts distinct trips and routes across **all** nearby platforms. The nearest-ten list is only a display limit. A current publication with no nearby stops produces zeros. Older payloads lack hourly data and the report returns null until restaged. A missed service day withholds the entire transit comparison.
* On upgrade, the scheduler restages the active service day if its hourly data is missing. The first successful restage updates the JSON and matching pickup records in a single transaction, even if the ZIP hash is unchanged. The ETag changes once. Repeating the same import leaves the data intact.

## Verification and recovery

Run from the repository root. Verification reads the current official feed by default and needs no database. For a reproducible test use the archived original ZIP from 24 December 2026, separate from the small metro-only test fixture. Set `METRO_TEST_DATABASE_URL` to a disposable PostGIS database for the migration and publication tests.

```sh
go run ./cmd/metro -surface -action verify
export SOFIA_GTFS_ZIP=/path/to/sofia-20261224-original.zip
go run ./cmd/metro -surface -action verify -file "$SOFIA_GTFS_ZIP" -day 2026-12-24 -json > /tmp/sofia-surface.json
go test ./internal/metrofeed ./internal/metro
```

The December 24 holiday replay has 121 routes, 3,148 platforms, 426 ordered patterns and 421 shapes. In the frontend repository, set `SOFIA_SURFACE_JSON=/tmp/sofia-surface.json` when running `npm test` to include that replay.

Write operations use `DATABASE_URL`. The `-surface -action publish` command validates the same data and publishes it atomically. Rollback with `-surface -action rollback` switches to the previous revision and pauses surface imports. If the first publication is rolled back, there is no previous revision and the endpoint returns 503. Resume with `-surface -action resume`. A same-day replacement requires an explicit publish after resume. Removing `-surface` selects metro operations.
