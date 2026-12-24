# Review business observations

Use this local command to advance the observation date of an existing map listing from reviewed, dated evidence. It reads a CSV and a local PostgreSQL database. It never requests a source URL or starts a scheduled job.

## Preview and apply

Run from the backend root against a local copy with migration 65 applied. Set `BUSINESS_REFRESH_DATABASE_URL` to an explicit PostgreSQL connection string with a loopback IP such as `127.0.0.1`. The command ignores the application's `DATABASE_URL`. Check the target database before starting.

```sh
go run ./cmd/business-refresh -file observations.csv
```

The preview opens a read-only transaction. Check the source links, dates, matched records and counts by category. The report includes `would_update`, `already_current`, `excluded_inserts` and the SHA-256 digest of the exact file. For a reviewed file, supply that digest explicitly.

```sh
go run ./cmd/business-refresh -file observations.csv -apply "REVIEWED_FILE_SHA256"
```

Replace the placeholder with the 64 hexadecimal digits from the preview. Changing the file requires a new digest. An apply rechecks the database matches and performs every change in a single serializable transaction. A mismatch or any write failure aborts the batch. Repeating an applied file reports the same dates as already current and writes nothing. Existing dates from earlier manual refreshes remain untouched and get no invented history.

## Evidence contract

Use the 24 December evidence format. Preserve this exact header and column order in a UTF-8 CSV up to 8 MiB. A byte order mark is accepted.

```csv
place_id,op,category,name,old_seen,seen,issuer,source,reference,evidence,metres,corroboration
```

- Each `refresh` requires a unique existing Google or AllThePlaces ID, exact current name and category, and an operational status. Manual IDs, unknown records and closed listings fail the file. Historical `insert` rows with blank `old_seen` are counted separately and excluded. An insert-only file fails.
- Use UTC `YYYY-MM-DD HH:MM:SS` with up to six fractional digits. Copy `old_seen` from the saved `scraped_at`. Record the source observation time as `seen`. It must be later than `old_seen` and no later than the current time. Omitted businesses retain every field.
- Review the exact branch against its address and supporting details. Supply an approved issuer and HTTPS source URL, a stable branch reference and an evidence description. The directory and barber domain lists in `evidence.go` cover the December sources. Review changes there before accepting a new host. Do not include credentials. An issuer and reference pair is unique per file and cannot move between places in recorded history.
- `metres` is an optional finite nonnegative distance. `corroboration` is an optional supporting reference. No fields are derived from distance alone.

The only update to `places` is `scraped_at`. Each change adds its identity, previous and new timestamps, evidence, file digest and recording time to `business_observations`. The audit survives later removal of a pin. No status, rating, review, contact, location or other map field changes. A listing observation alone cannot verify that a shop is trading today.

## Local verification

`go test ./cmd/business-refresh` covers the CSV and target restrictions. Run `sh cmd/business-refresh/test.sh` for the full transaction suite with a disposable PostGIS container and a locally cached `postgis/postgis:18-3.6` image. It checks read-only preview, replay, stale and reassigned evidence, rollback after a closed record, and preservation of ratings and unobserved businesses.

An isolated rehearsal using the 24 December CSV seeded 433 existing rows from the recorded previous timestamps. The preview identified 204 groceries, 149 sports venues, 58 barbershops and 22 car washes, excluding 72 historical additions. The first apply recorded 433 changes and the repeat recorded zero. No application database was modified.
