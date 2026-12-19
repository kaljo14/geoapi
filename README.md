# GeoPulse · Sofia listing collection

Run commands from the backend root with Go 1.25+, Python 3.10+ and Docker for the database tests.

## Listing cover photos

Each offer in `offers` and `archive` from `/api/rental-offers` and `/api/sale-offers` includes `image_url`, an HTTPS property photo URL or `null`. The same field is available on the local routes. The collectors take one cover from each portal’s catalogue. Images remain on the portal’s servers and may expire. Clients should hide missing or failed images.

The next successful scan supplies covers for active listings. Existing snapshots need no migration. Photo changes do not create market events or history entries. Rebuild the ingestion jobs with the updated parsers because earlier ingestion binaries reject unknown fields.

## Sofia apartments for sale

Migration 53 registers independent sale sources with their own locks, cursors, IDs and history. The production apartment-sales CronJob and the local Compose stack in `../my-map-retail` run each source every three hours, including weekends, at 00:20, 03:20, …, 21:20 UTC. A sleeping host skips missed slots. The local API serves `/api/sale-offers` and `/api/local/sale-offers`. Prices are total EUR asking prices. The portal clock marks the start of the last successful scan. A failed scan leaves the previous inventory intact.

- Address.bg checks the Sofia apartment search in price order, excludes inactive cards and uses approximate search pins. Every page must be present. The site can reorder listings during a long scan. At most 1% movement in the total and 1% identical cross-page repeats are allowed. Conflicting repeats, repeated pages and duplicates on the same page fail the scan.
- BulgarianProperties covers Sofia apartments, studios and penthouses. It also includes multi-unit apartment offers, with starting prices and ranges marked. Only catalogue map pins with matching IDs inside Sofia are used.
- Home2U reads the studio, one-bedroom, two-bedroom and multi-room sale pages through the public catalogue pagination. Project ads are excluded. Individual listings without coordinates remain searchable.

Try a full read without publication from this checkout. Replace `address_sale` with `bgproperties_sale` or `home2u_sale` as needed.

```sh
go run ./cmd/ingest collect --source address_sale --live --dry-run --python scraper/.venv/bin/python
```

A successful run records observations, price and other terms changes, withdrawals and relistings. Withdrawal requires three or more misses spanning at least 24 hours. A drop above 30% blocks publication. History records asking prices, not closing prices. The local collectors store every successful observation, so monitor disk usage for the large Address catalogue.

## BulgarianProperties

Use the [Sofia shop catalogue](https://www.bulgarianproperties.com/Shops_in_the_town_of_Sofia/index.html) with the authorized local setup. Check the [terms](https://www.bulgarianproperties.com/terms_of_use.htm) and [robots rules](https://www.bulgarianproperties.com/robots.txt) before enabling another deployment. This scope includes offices and restaurants listed under shops. It does not cover every commercial listing on the portal. The collector avoids the legacy search query, checks the entire mixed catalogue for missing or duplicate cards and visits only monthly rental details. No photographs, agent data or descriptions are saved.

```sh
go run ./cmd/ingest replay --source bgproperties --file testdata/bgproperties.jsonl --dry-run
go run ./cmd/ingest collect --source bgproperties --live --dry-run --python scraper/.venv/bin/python
```

The Python entry requires explicit live mode and emits a complete scan to stdout. Only the shared Go writer publishes. The old truncate-and-reload path has been removed. Source-specific locks, cursors and offer keys keep this scan independent of Address.bg. The portal ID must match the canonical URL. Keep the original URL with each observation. The parser reads the current discounted price, handles undisclosed prices and records starting rents, area ranges and VAT. No unit price is calculated from a range.

Migration 47 freezes the older BulgarianProperties data and adds source-aware rent history. The local API exposes both portals at `/api/local/rental-offers` and retains `/api/local/address-offers` for Address.bg. Run `sh test/address-ingest.sh` to exercise both adapters, migrations and source isolation with synthetic fixtures.

## Collect Address.bg directly from the site

The collector starts at the [Sofia rental search](https://address.bg/rent/sofia/l4451?estateTypes=16,6,1,13,20,28,29,26,22,19,21,25). No partner credentials, integration or input file are needed. Check [terms of use](https://address.bg/terms-of-use), [robots rules](https://address.bg/robots.txt) and permission for the intended use and retention before a live run. The collector was tested against the live public HTML on 2026-12-16. The local map Compose service schedules collection.

```sh
python3 -m venv scraper/.venv
scraper/.venv/bin/python -m pip install -r scraper/requirements.txt
go run ./cmd/ingest collect --source address --live --dry-run --python scraper/.venv/bin/python
```

The command prints counts. Without a database, `compared=false` means no previous state was consulted. The Python entry point `scraper/.venv/bin/python -B scraper/scrape_address.py --live` emits the complete normalized scan to stdout instead. It no longer writes CSV, calls a geocoder or upserts the legacy table. Avoid saving real scans in Git.

The collector uses one worker with at least two seconds between requests. It checks robots rules, retries transient failures up to twice and stops on redirects, access denial or challenge pages. It reads the HTML-encoded `:offers-object` JSON and checks each page against the advertised page number, final page and total. Limits are 100 pages, 2,000 offers and 8 MB per response. A changed schema, repeated ID, failed detail request or incomplete scan aborts publication.

The collector requires active rentals (operation 2) in Sofia (location 4451) with EUR currency. Rent defaults to monthly when the source omits the period. Explicit conflicting units fail validation. Hidden prices remain unknown. VAT remains unknown. Only listings without search coordinates trigger detail requests for map pins and floor. All portal pins are marked approximate. A recognized page without coordinates keeps the offer in `unplaced_offers`. Raw HTML, descriptions and agent contacts are excluded.

## Live verification on 2026-12-16

The search reported 50 rentals over three pages (20, 20, 10). All 50 listing URLs matched links in the search HTML. The returned categories included 23 shops, 15 offices, seven workshops or warehouses, three office buildings or shopping centers and two land plots. The existing estate type filter includes land.

The CLI published 50 distinct IDs and 29 valid points into a disposable PostGIS instance. The other 21 detail pages provided no map pin, so the offers remained searchable in the unplaced view. All 50 initial events were suppressed. A background JavaScript detection script on ordinary pages is compatible with collection. Explicit challenge responses still stop the scan. Live offer 483405 confirmed the nested floor markup for ground level. These counts describe the test run and can change on subsequent scans.

## Verify offline

```sh
go run ./cmd/ingest replay --file testdata/address/baseline.jsonl --dry-run
sh test/address-ingest.sh
go test ./...
```

The script uses the virtual environment above or an absolute interpreter path in `PYTHON`. It runs Python tests, starts an isolated PostGIS container, runs Go tests with the simulated portal and migration 000045 in a temporary schema, checks rollback and removes the container. No portal requests occur. The versioned JSONL fixtures contain a header with scope, observation time, page sizes, last page and total, followed by one row per source ID. Amounts use decimal strings. The old unversioned snapshots lack completion evidence and are excluded.

Verified results with synthetic pages and PostGIS 16

| Input | Result |
| --- | --- |
| Two search pages, two detail pages | Four offers, three pins, one unplaced and four suppressed new events |
| Same snapshot twice | Second run superseded, no extra observations or events |
| Changed rent | One price event from EUR 880.75 to EUR 900.00, original first-seen time retained |
| Invalid final row or injected failure before commit | Failed run, unchanged offers, events and cursor |
| Older replay, concurrent worker or 50% drop | Superseded, busy or rejected respectively |
| Three or more consecutive complete misses spanning 24 hours, then return | One withdrawal and one relisting |

## Publish to the persistent local map

With the sibling my-map Compose stack running, use `docker compose run --rm --build --no-deps address-collector --apply` from my-map. This explicit live-only target connects to the private Compose database and is unavailable for replay. The guest UI reads `/api/local/address-offers` when LOCAL_MAP is enabled. Legacy reads are unchanged. The local address-scheduler service runs `/ingest schedule-local` at 09:00, 12:00 and 15:00 Europe/Sofia, Monday to Friday. Migration 46 freezes the legacy baseline. The history view combines it with change events and their observations. All successful scans remain in offer_observations. Matching uses Address.bg ID only. No production scheduler is installed.

## Inspect a disposable publication

Use a fresh disposable container. The CLI ignores DATABASE_URL and requires a loopback port, database name and matching database comment. Use a separate instance for live versus synthetic scans to keep their histories independent.

```sh
db=$(docker run -d --platform linux/amd64 -p 127.0.0.1::5432 \
  -e POSTGRES_DB=ingest_disposable -e POSTGRES_HOST_AUTH_METHOD=trust postgis/postgis:16-3.4)
port=$(docker port "$db" 5432/tcp | cut -d: -f2)
until docker exec "$db" pg_isready -h 127.0.0.1 -U postgres -d ingest_disposable; do sleep 1; done
docker exec -i "$db" psql -U postgres -d ingest_disposable -v ON_ERROR_STOP=1 \
  -c "COMMENT ON DATABASE ingest_disposable IS 'geopulse-disposable'" -f - < migrations/000045_offer_ingestion.up.sql
go run ./cmd/ingest replay --file testdata/address/baseline.jsonl --disposable-port "$port" --apply
go run ./cmd/ingest replay --file testdata/address/changed.jsonl --disposable-port "$port" --dry-run
docker exec "$db" psql -U postgres -d ingest_disposable -c 'SELECT external_id, fields FROM unplaced_offers'
docker rm -fv "$db"
```

For permitted live collection, use the same setup and substitute `go run ./cmd/ingest collect --live --python scraper/.venv/bin/python --disposable-port "$port" --apply` for the replay commands. Omit `--apply` to preview a diff. Disposable replay has no scheduler. Events stay suppressed. The serving API and legacy tables remain unchanged.

A session advisory lock covers the full scan. A subsequent writer marks interrupted runs failed after acquiring the lock. Complete scans advance the observation clock atomically with history, events and current offers. A drop over 30% from the last complete scan stops publication for review. The portal ID determines identity even when a URL is reused. Replay retains the scan clock and never advances state with older data.

### Home2U Sofia rentals

The local Home2U scheduler checks the English shop and office rental catalogues at 09:00, 12:00 and 15:00 Europe/Sofia, Monday to Friday.
Run a read-only validation with `go run ./cmd/ingest collect --source home2u --live` after installing the scraper requirements.
The English card post ID identifies each listing. Neighborhood-only offers appear in Browse rentals → No pin.
Empty, malformed, duplicated or paginated catalogues stop publication. Review pagination before either catalogue reaches 16 cards.
The shared ingestion guard rejects drops over 30%. Withdrawal requires at least three complete misses spanning 24 hours.
A returning listing is relisted with its history intact.
