# Sofia metro service

GeoPulse extracts the scheduled service for a day in Europe/Sofia from [Sofia Traffic GTFS](https://sofiatraffic.bg/en/info-center/gtfs-danni). It joins metro trips to their stop times and shape IDs after applying service calendars and exceptions. Surface transport tables remain independent. Projected stations belong exclusively to the map’s planning overlay.

## Installation and verification

The API runs migration 63 on startup. It preserves the legacy line tables and copies the prior station memberships when available. Before the first successful import, the service date and revision are empty strings. A new database starts empty.

Run these from the repository root. Verification is read-only and needs no database. The image provides the same commands as `/metro`.

```sh
go run ./cmd/metro -action verify
go run ./cmd/metro -action verify -file testdata/metro/sofia-20261224.zip -day 2026-12-24
make test
go test -race -count=1 ./internal/metrofeed ./internal/metro
```

Set `METRO_TEST_DATABASE_URL` to a disposable PostGIS database to include isolated schema, migration, API geometry, tile and rollback tests. See [the audit fixture](testdata/metro/README.md) for reproducing the full-feed comparison. Use the reduced ZIP only for offline tests.

## Publication

Set `METRO_REFRESH=1` on the API after the migration is in place. The worker checks immediately and hourly. It downloads the current feed when today's service is missing and retries after a failed check. Look for `published metro service` and `metro refresh failed` in the API logs. If a day is missing, compare the last service date with announcements and check the reason before changing any validation rule.

For an announced change during the day, verify the specific full ZIP first. Use the same file for publication with the API's `DATABASE_URL` in the environment. The importer will refuse future service dates, older service days and paused publications.

```sh
go run ./cmd/metro -action verify -file "$GTFS_ZIP"
go run ./cmd/metro -action publish -file "$GTFS_ZIP"
```

A transaction records retrieval time, service date, feed version and SHA-256, checks connectivity and switches the active pointer. Failed imports leave readers on the previous service. Repeated publication of the same archive and day reuses its revision. Cleanup keeps active, previous and all snapshots up to seven days older than the published day.

| Interface | Expected on 24 December 2026 |
| --- | --- |
| `GET /api/metro/stops` | 63 line memberships, 50 stop IDs, one revision and service date |
| `GET /api/metro/shapes` | Eight ordered directional LineStrings, two per line |
| Martin `metro_network/8/144/94?revision=<revision>` | Four layers named `metro_line_M1` through `metro_line_M4` |
| Legacy Martin views | Read the active publication. Shared M1/M4 segments both face east for consistent offset rendering. |

## Recovery and review

`/metro -action rollback` switches back to the previous publication and pauses automatic and manual publication. On the first import this restores the legacy data. Verify the station count and revision. If falling back to unversioned tiles, roll Martin to clear its in-memory cache. Existing map tabs refresh service every 15 minutes while a service layer is enabled. Reload to check immediately.

After resolving the problem and verifying the corrected ZIP, run `/metro -action resume` and explicitly publish the correct archive for an immediate same-day refresh. Resume only clears the pause. Reversing migration 63 drops the snapshot history and requires reverting dependent consumers first.

The expected routes and stop order in `internal/metrofeed/geometry.go` deliberately reject unreviewed closures and extensions. Before an opening, confirm an operator notice and scheduled trips in both directions. Update the reviewed order, shared sections, database validation in `internal/metro/publish.go`, fixtures, tests and the infrastructure smoke check together. Coordinate the removal of planned pins with the map release.
