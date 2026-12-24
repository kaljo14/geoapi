# Scheduled surface transport in Sofia

The surface layer comes from [Sofia Traffic's static GTFS](https://gtfs.sofiatraffic.bg/api/v1/static). A platform is visible only when an active trip calls there on the Sofia service date. Calendar exceptions take precedence over weekly schedules. The map shows scheduled service and minimum transfer times. It has no real-time arrival or cancellation information.

## Rollout

Apply migration 66 before starting the updated backend. It adds empty tables and a publication pointer. It leaves metro and legacy GTFS tables intact. With a database and `METRO_REFRESH=1`, the backend checks on startup and at minute 13 every hour. Set this on the existing backend. No separate job is necessary.

A PostgreSQL advisory lock limits scheduled work to one backend across restarts. Two or more active property collectors started within the last 95 minutes defer the check by five minutes. The worker downloads one ZIP and processes due networks sequentially. Each network advances once per Sofia day after validation, independently of the other. The CLI runs outside the scheduler lock, so avoid manual imports during scheduled work.

`GET /api/metro/surface` returns 503 until the first successful publication. After that it serves the last valid revision, including when a refresh fails. Verify that `service_date` matches today's date in Europe/Sofia. The web app labels earlier service as outdated. A response includes the feed version, coverage dates, retrieval time, archive SHA-256, platform records, ordered route patterns and shapes. Stops are keyed by GTFS stop ID. A public stop code or route number may identify several modes. The matching PostGIS points for site reports are in `surface_stops` where `snapshot_id = (SELECT active FROM surface_publication)`.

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
