# GeoPulse · Sofia listing collection

[Connect a read-only Sofia market and location analyst](cmd/mcp-server/README.md) using the local MCP server.

For replay backups of future local scans, set `INGEST_ARCHIVE_DIR` to an absolute, writable directory on a persistent worker volume. A successful local apply records a relative `ingestion_runs.artifact_ref` such as `imot_sale/<sha256>.jsonl.gz`. The filename hashes the original file bytes. The database scan hash represents the parsed content. The collector saves validated JSONL before publishing, so a failed publication can leave an unreferenced artifact. Replay accepts plain or gzip-compressed JSONL. Measure compressed daily volume and size retention and backups before enabling an archive on every worker.

Run `scraper/export_observations.sql` with psql and a read-only database role to produce CSV for analysis. Pass `market=sale` or `market=rent` and an inclusive `from_day` and exclusive `until_day` in Sofia time. The export includes failed and quiet runs with blank listing fields. Imot omits identical observations in PostGIS. Use archived scans for exact inventory from those runs as coverage builds.

Run commands from the backend root with Go 1.25+, Python 3.10+ and Docker for the database tests.

## Listing location evidence

See [Sofia listing location review](scraper/location_review.md) for the pilot, review queue, publication checks and rollback. Migration 61 introduced the location review tables. Migration 72 adds dated commercial details for the current observation. Apply the repository migrations before running the new API or gallery worker. Derived pins remain disabled until a rule is released and the individual proposal is approved.

The [commercial quality report](quality/REPORT.md) covers the 30 December 2026 Sofia inventory, source checks, parsing controls, cadastral ambiguity and cross-portal comparisons. [Run the offline benchmarks](quality/README.md) to check the counts, reproduce the reader comparisons or replay trusted historical inputs. The measured changes are a local simulation. There is no automatic fill of locations, history or prices.

## Listing photos

Active rental and sale cards return one preview in `image_urls` when a saved detail gallery exists. Otherwise they retain the catalogue photos. Archived cards include all available saved links. `image_url` remains the cover for older clients and scans. Collectors store URLs from catalogue galleries and any detail pages they already visit. Photos remain on the portals and may expire. Photo changes do not create market events or history entries.

Set `COLLECT_GALLERIES=1` on the single API replica to continuously collect detail galleries for existing and new active offers across rentals, sales and regional sales. Each portal has a serial reader. It checks robots rules, processes up to 100 offers per batch and saves results individually in `offer_galleries` (migration 59). Pending offers go first, changed listings become eligible immediately, successful reads refresh after seven days and empty results retry after 12 hours. Failed refreshes preserve stored links. Catalogue scans cannot overwrite these galleries.

Migration 60 adds a nullable `image_prefix` to `offer_galleries`. On successful refresh, galleries sharing an HTTPS directory store that directory once and keep ordered suffixes in `image_urls`. A null prefix means absolute URLs. The API always returns absolute URLs. Apply migration 60 before running the new API. For rollback, stop the collector and API, run the down migration to restore absolute URLs, then start the older version.

Opening an active offer requests `?view=photos&offer_source=address&offer=123` on the same offers endpoint. Add `region=oblast` for regional sales. The API returns the stored gallery first. While the backfill is running it can also fetch a missing gallery on demand and persist it. If a portal is unavailable, the viewer uses stored photos. Archived listings use only stored photos.

Rebuild the API and collectors together. Older ingestion binaries reject unknown fields. The API applies the gallery migration at startup. Outside Docker, run the API from the backend root with the scraper dependencies available to `python3`.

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

### Imoti.bg in the local Sofia monitor

Migration 54 adds commercial rentals (`imoti`) and apartment sales (`imoti_sale`). Local Compose runs rentals on weekdays at 09:00, 12:00 and 15:00 Sofia time and sales every three hours at 20 minutes past the hour UTC. To preview either source without writing data, use the Python environment described above.

```sh
go run ./cmd/ingest collect --source imoti --live --dry-run --python scraper/.venv/bin/python
go run ./cmd/ingest collect --source imoti_sale --live --dry-run --python scraper/.venv/bin/python
```

The collector checks the Sofia city catalogue, total, page numbers and card counts before filtering. It accepts offices, shops, commercial premises, restaurants and warehouses for monthly rent and apartments, maisonettes and studio/attic listings for sale. It uses the original portal ID, strips search suffixes and records gallery links without downloading images. Listings appear under No pin. A price below €1/m²/month for rentals or €100/m² for sales is a review heuristic. The collector logs the suspect amount and leaves the price unknown instead of guessing a multiplier.

**Duplicate checks**

1. Identical IDs count once. Conflicting repeats and repeated pages stop publication.
2. Within each market, only candidates with the same district, type and area need detail requests. Compare floors and descriptions in memory. Keep the priced ad first, then the lowest ID. Different credible prices or different floors prevent automatic merging. Descriptions must match after normalization or share at least 40 three-word phrases covering 35% of the larger set with a known matching floor. The collector logs suppressed IDs and unresolved groups to stderr. Check `docker compose logs imoti-scheduler imoti-sale-scheduler` in the retail app.
3. For cross-portal review, open **Possible matches** in the monitor. Compare the original ads, including layout, floor and distinctive details. Equal prices and areas alone do not establish identity. To group two confirmed active listings in the local database, run the following from the backend root with the actual source names and IDs.

```sh
docker exec -i lonctus-local-database-1 psql -U postgres geopulse \
  -v imoti_source=imoti_sale -v imoti_id="$IMOTI_ID" \
  -v other_source=address_sale -v other_id="$ADDRESS_ID" < scraper/group_imoti.sql
```

Expect two updated rows. The command skips missing, withdrawn, already grouped or cross-market pairs. The combined API shows one active card with alternate links, preferring fewer missed scans, a pin, then a known price. Only the displayed listing contributes activity and price history while grouped. Both source histories remain in the database. If the primary listing is withdrawn, the remaining active listing appears automatically. To undo a mistaken grouping, clear `offers.property_group` for the returned group UUID.

### Imot.bg — all Sofia city sales and rentals

Migration 55 registers `imot_sale` and `imot` for **www.imot.bg**. The earlier `imoti_sale` and `imoti` sources are separate. The new collectors use the portal's [Sofia sales](https://www.imot.bg/obiavi/prodazhbi/grad-sofiya) and [Sofia rentals](https://www.imot.bg/obiavi/naemi/grad-sofiya) district indexes. These include the settlements under **град София** and exclude **област София**. All property types are eligible, including land. Wanted ads and holiday accommodation searches are outside these two catalogues.

Run from the backend root with the Python environment described above.

```sh
go run ./cmd/ingest collect --source imot_sale --live --dry-run --python scraper/.venv/bin/python
go run ./cmd/ingest collect --source imot --live --dry-run --python scraper/.venv/bin/python
```

Local Compose runs `imot-sale-scheduler` every three hours and `imot-scheduler` at 09:00, 12:00 and 15:00 Sofia time on weekdays. Use the **Imot.bg** filter in the monitor or browse **No pin** in the listings sidebar. The public cards identify the neighborhood. No precise coordinates are inferred. Sales use total asking prices and rents use the monthly convention. Prices on request remain unknown. USD offers retain the original amount in `price_usd` and are excluded from EUR calculations.

**Coverage and cleaning**

- The portal returns 40 cards per page and caps broad searches at 1,000. Split capped districts recursively by floor area. Overlap the endpoints so fractional sizes are covered. Verify that every ID on the capped first page appears in the narrower results. An unresolved cap, wrong scope, incomplete page or conflicting ID aborts publication.
- If an unfiltered rental page has a valid range and a different nonzero card count, discard the attempt and fetch the district again. For a persistent mismatch with an exact total, rebuild the district from independent searches up to and from 80 m². Require the exact number of distinct IDs and every ID seen during the fresh attempt. Only the replacement pages contribute to the scan. Up to three changing districts may be revisited once after the others. If validation still fails, the previous complete scan stays in place.
- Compare each district against the portal's index, allowing four ads or 4% drift, whichever is larger. Check the combined city count within 2%. These counters can lag the underlying pages. Compare counts before suppressing reposts. The final JSONL manifest counts published rows on each contributing results page.
- Keep the numeric serial from the original ad URL as a source-specific ID. Collapse repeated IDs. For different serials, require the same neighborhood, type, area, price, VAT, known floor and digest of the normalized catalogue excerpt with at least 17 distinct words. Keep the lowest serial and expose other URLs under **Matching ad**. These matches are heuristic because agencies sometimes reuse descriptions. No raw descriptions, contact fields or image files are stored.
- **Possible matches** shows weaker candidates within Imot.bg and across portals for review. To confirm a pair after comparing the detail pages, use the grouping command above with `imoti_source=imot_sale` or `imoti_source=imot`. The two records must belong to the same market. Overlapping amounts alone never confirm a match.

For a long manual crawl, set `IMOT_CHECKPOINT_DIR` to a dedicated private directory. An interrupted attempt can reuse parsed pages for up to two hours. Use a separate directory for each concurrent run of the same market. After a successful collection the next attempt starts fresh. A partial crawl is never emitted as a complete scan.
