# Reproducing the Sofia commercial audit

[Read the results and limits](REPORT.md) · [Independent review](review/independent-supplement.md) · [Anonymous outputs](results) · [Input fingerprints](inputs)

Run commands from the **backend root**. Use a full clone of the feature branch with its original commits. The backend baseline is `d9bda14cbb1a2cc40221ff2ff4d13afca195f0dc`. The UI baseline is `f54d1b448420ea3bf5e186c4000c13044e0042dd` in the sibling frontend repository. The paired regressions read immutable revisions from Git. Keep these commits reachable. A shallow or squash-only copy can still reproduce the anonymous scores.

## 1 · Recalculate the public scores

No database, browser, credentials, portal requests or third-party modules are needed for this part. Use Python 3.11 or newer.

```sh
python3 -B quality/metrics.py --check
python3 -B quality/reading.py | diff -u quality/results/reading.json -
python3 -B quality/explorer.py > ../Sofia-commercial-evidence.html
python3 -B quality/explorer.py --controls > ../Sofia-control-scores.json
```

[observations.json](results/observations.json) contains grouped frequency cells with symbolic equality indicators for street names. Each row represents its encoded count, with neither IDs nor addresses. [metrics.py](metrics.py) expands those counts and reruns the same decisions for each stage. The headline is `combined.inventory.field_stages.undisputed_structured`. The pilot is `combined.pilot`. `combined.matched` restricts coverage to stable checks. `matched_floor` and `matched_vat` always use matched labels, even on an inventory-wide row. `latest` is the earlier 390-attempt experiment. `separate_cards` is a disjoint, incomplete-payload sensitivity check. None of these cohorts should be summed.

## 2 · Run parser and integration tests

The measured environment used Python 3.14.4, Go 1.26.5, golangci-lint v2.14.0, Node 24.21.0 and local Docker with Linux amd64 PostGIS images. Direct research dependencies are pinned separately from production. With the existing environment use `PYTHON=../venv/bin/python`. For a new environment run the following.

```sh
python3 -m venv ../audit-venv
export PYTHON="$PWD/../audit-venv/bin/python"
"$PYTHON" -m pip install -r quality/requirements.txt
quality/verify.sh
go build ./...
go vet ./...
quality/integration.sh
```

The Python checks replay all synthetic challenges and both test suites. The database script creates its own loopback-only, marked, disposable PostGIS 16 instance and removes it on exit. Go tests run serially across packages. No supplied production database URL is needed. The database suite also takes two invented ads with the same numeric ID through the real Python batch reader, Go writer, migrations and HTTP detail responses. It checks removals, missed scans and separation of the two markets. The application version of the migration, gallery storage, current view, exact SQL projection, withdrawals, grouping and data-validation cases are tested separately from the benchmark.

Open the generated HTML file directly. Its six samples and eight evidence rules use anonymous results only. The optional browser check is `node quality/explorer-smoke.mjs ../private/browser ../Sofia-commercial-evidence.html`. It runs 192 evidence selections, 148 historical scan checks and 56 synthetic comparisons across four widths and fails on unexpected network access.

The control scores separately report coverage (claims made / cases), decision accuracy (true positives plus true negatives / cases), precision (true positives / claims), recall (true positives / expected positives) and false positive rate (false positives / expected negatives). No reader or no denominator gives a null. These are rates for deliberately challenging examples. They do not predict the error rate on unsampled listings.

[controls.py](controls.py) reconstructs the original parser, pre-reveal checkpoint and intermediate releases from Git in isolated Python processes. [first-freeze.diff](review/first-freeze.diff) restores the initial reader from the committed checkpoint. Checksums cover the initial files, [sealed cases](review/sealed.py), [coded windows](review/grammar.json) and pre-review [context scorer](grammar.py). Subsequent replays after looking at failures are regression tests. `quality/verify.sh --scores` runs only the public field recomputation.

In the frontend worktree, install the locked packages and run the actual component and map tests. The optional transit fixture is unrelated to listings. The browser test requires Chrome and Playwright installed in a separate directory, with no change to the app lockfile.

```sh
cd ../my-map
npm ci --ignore-scripts --no-audit --no-fund
SOFIA_SURFACE_JSON=../../business-selection/checks/sofia-surface.json npm test
npm run lint
npm run build
# Optional, uses the installed local Playwright 1.66.0 package
node tests/commercial-smoke.mjs ../private/browser
node tests/commercial-map-smoke.mjs ../private/browser
cd ../neofyis-geopulse
node ../my-map/local/export-market-pins.mjs | cmp - internal/handler/commercial_pins.json
```

Omit the `SOFIA_SURFACE_JSON` assignment if that optional fixture is unavailable. The synthetic browser comparison runs English and Bulgarian at 320, 390 and 1280 pixels. It checks valid data, missing and stale evidence and conflicts. The second Chrome test runs the guest app on loopback with controlled delivery of the viewport and map tiles. It checks a rendered feature in each response order, including before the delayed tiles are released. Neither test needs an account or running API.

The last command checks the backend's embedded copy of the frontend's existing SofiaPlan area policy. If the browser's commercial list, buffered polygons or aliases change, regenerate this JSON with the same exporter and repeat the parity and historical checks. Never generate listing positions from this file.

## 3 · Restore private history

The complete replay requires the original **trusted** pg_dump custom-format backups and the private inputs below. They are intentionally outside Git. Only use dumps that you are authorized to process. No protected source data comes with a public checkout. The script allocates a fresh directory with mode 0700, mounts dumps read-only, restores selected tables in a network-isolated PostGIS 18 container with no host port, runs the SQL and drops the container on exit. It never uses an application database URL. Pre-cache Docker images, Go modules and frontend dependencies for air-gapped use.

For a minimal single-backup run including inventory, data health, temporal checks, the migration benchmark, registry comparisons and unit stress tests, use a **new output directory** on each run. Go and the backend dependencies are required to extract the actual compiled API street checks.

```sh
umask 077
export PYTHON="$PWD/../venv/bin/python"
quality/replay.sh ../private/new-minimal \
  ../../../backups/geopulse-before-business-selector-20261230-152026.dump
```

Full local invocation, including the three main snapshots and the two small mirrors, in argument order below. Use the private source paths belonging to this worktree. Adjust directories if copied elsewhere.

```sh
umask 077
export PYTHON="$PWD/../venv/bin/python"
out=../private/new-full
PLACES=../private/places-v1.jsonl \
ARCHIVE=../../property-history/private/release-v1 \
LEDGERS=../private/ledgers-v3 \
PBF=../../business-selection/checks/input/Sofia.osm.pbf \
FRONTEND=../my-map \
quality/replay.sh "$out" \
  ../../../backups/geopulse-before-business-selector-20261230-152026.dump \
  ../../../backups/geopulse-pre-picker-20261223-1023.dump \
  ../../../backups/geopulse-before-market-time-20261228-213046.dump \
  ../../../backups/pi-20261216/schema47.dump \
  ../../../backups/pi-consolidation-*/staged.dump
"$PYTHON" -B quality/check.py "$out"
```

The final glob must expand to exactly one path. See [snapshot hashes](inputs/snapshots.sha256) for role order and [reference digests](inputs/references.sha256) for the exact release files. The full comparator verifies both input manifests, all 15 copied check ledgers, [34 derived files](inputs/derived.sha256), all 29 JSON outputs and both private queues. The five optional reference files are fingerprinted at start and finish. An intentionally reduced run will differ. Score checks use bytes to catch denominator, field, formatting or ordering changes without printing sensitive contents. The network-isolated restore image in the reference run was `postgis/postgis:18-3.6` at digest `sha256:4a43e3c3e5d55b9208240fc71db543b79c638766280c625a425bd0a2390989c4`.

* `LEDGERS` is a private directory of coded sample observations, including the frozen controls, revisits, cards and grammatical tags. [Expected counts and hashes](inputs/inputs.json). The script copies only named files to `checks/`, checks for concurrent changes and validates membership, observation, scope and age. It does not retrieve old pages.
* `ARCHIVE` must be the private research `lonctus.history.v1` release with a manifest and verified capture and observation tables. The combined 503-attempt study requires both this and the complete ledgers. The archival join excludes the source application's own copies.
* `PBF` is the pinned Sofia OSM extract. `PLACES` is the pinned normalized Overture input. Both are optional independent spatial tests. [Overture reader](overture.py) contains a separate, bounded download mode. The normal replay uses local files only. [Attribution and limits](REPORT.md#scope-of-access-and-attribution).
* With the OSM input, [roadcheck.py](roadcheck.py) also compares masked road types. It aggregates each census and optional Places group by a whole district and transliterated name. Each probe source is excluded from all predictor votes when scoring that source. `reference` reports independent agreement, disagreement, unresolved outputs and abstention. `snapshots` compares competing readings with publisher URL labels. For a completed replay, run `"$PYTHON" -B quality/roadcheck.py --report "$out" | diff -u "$out/results/road-types.json" -`. These counts only prioritize private checks.
* `FRONTEND` is the matching sibling worktree with its original Git history and locked dependencies installed. The replay compares the actual current map and pairing functions with temporary copies of the original sources and the intermediate terms checks at `16b3545`. [pins.py](pins.py) runs the old and current compiled inventory predicates on the same restored rows. [map-timing.mjs](map-timing.mjs) measures delayed map readiness on the same points with the real Vue layer and a controlled map. Counts and failure cases are in [maps.json](results/maps.json) under `pin_validation`. Select the client revision first, then the snapshot and market. The intermediate `wait` stage uses `414fa1f`. The two pending-tile tests measure immediately after the style and listings are both available, while unrelated tiles are withheld. Within those sections `before` and `after` apply the earlier and later API policies to that client. The `sql` result uses the matching API revision.
* Optionally add `PIN_TIMINGS=1` with `FRONTEND` for `pin-timings.txt`. Rows give market, operation, median and maximum execution time in milliseconds. One warm-up followed by nine measurements uses PostGIS with JIT and parallel gather disabled, alternating test order. Timing is excluded from digest comparisons.
* [edges.py](edges.py) generates the two independent review panels for saved searches. The replay compares PostGIS with the browser and exact rational triangle arithmetic. `slopes` in [maps.json](results/maps.json) contains the before and after decisions. `inclusive` reconstructs the intermediate edge-only guard.
* [projection.py](projection.py) creates an isolated shadow schema, shifts both clocks by the same amount, applies the real migration and gallery statement and rolls back. [api.py](api.py) exports compiled Go SQL through a test-only hook. The database never receives original page HTML. No run publishes locations.
* [upgrade.py](upgrade.py) shadows the entire old evidence table and verifies the candidate fingerprints, the effect of the upgrade on street clues and another legacy write. [releases.py](releases.py) uses the current files and the pinned pre-review revision `21f587e0aa94d8968a91a4c61ce3d42bae355c89`. The two [release comparisons](results/releases.json) run in temporary, rolled-back schemas. The ordinary integration test also exercises a rollback with a legacy approval and two simultaneous PostgreSQL sessions. All approvals, edition changes and release actions in these tests involve invented claims.

### Optional historical browser test

After the full replay, run the [font delay test](map-glyphs.mjs) with the same Chrome and Playwright installation as above. It bundles the real frontend layer, once at `62edfa0` and once with the current source, and renders the 137 saved rental observations across three dates in memory with temporary, sequential IDs. Only the local browser receives positions. The local server has no data endpoint. It supplies the scripts and a delayed, empty glyph response. The test blocks external requests. It uses fixed views of 1,400 × 930 and 2,300 × 2,250 pixels and measures after two seconds, then again after releasing the response. Extremely slow machines and changes to browser rendering can affect the pending count. This check is separate from the 29 deterministic JSON comparisons.

```sh
node quality/map-glyphs.mjs "$out" ../my-map ../private/browser > "$out/optional-map.json"
diff -u quality/inputs/optional-map.json "$out/optional-map.json"
```

### Additional backups

The optional [comparison](mirrors.py) checks for further records in five other local backups. It streams the selected tables from read-only mounts through `pg_restore` in containers with networking disabled. It compares column lists and the multiset of row digests, including repeated rows. No SQL runs. The [expected results](inputs/optional-copies.json) include one truncated input, excluded in its entirety. This comparison is separate from the five-backup replay. Keep the same argument order when using `--check`.

```sh
"$PYTHON" -B quality/mirrors.py --check \
  ../../../backups/geopulse-before-business-selector-20261230-152026.dump \
  ../../../backups/pi-consolidation-*/staged.dump \
  ../../../backups/geopulse_20260413_111450.dump \
  ../../../backups/geopulse_20260413_111452.dump \
  ../../../backups/geopulse.dump \
  ../../../backups/pi-20261216/pre-deploy.dump \
  ../../../backups/pi-consolidation-*/rehearsal.dump
```

### Missing scan membership

The [field continuity test](REPORT.md#what-a-previous-observation-can-predict) uses [direct observations](continuity.sql) for the active inventory in each of the three main backups. It hides the last floor, VAT and position separately. The output shows two seven-day cutoffs. A reused observation does not reset its timestamp. The protected intermediate files contain observation keys and ordinal equality codes for positions and terms. They omit all point coordinates and URLs.

The [historical comparison](REPORT.md#recovering-missing-scan-membership) uses [membership.sql](membership.sql) and [membership.py](membership.py). These stream each backup's run records, observation digests, events and last-seen clocks. The original historical results remain in `timeline.json`. The [additional comparison](results/membership.json) contains the independently recovered sets as aggregates, the comparison with masked reuse lists and bounds on every incomplete scan. A single-backup replay can recover the 19 December complement. Both exact 22 December checkpoints need the matching earlier backup.

The private `recovered-members.jsonl` contains sorted observation IDs for the three source sets identified by recorded evidence. Use the same backup and the recorded market and timestamp. Integer IDs are not portable across independent histories. Nothing is imported into the application. The fourth, conditional set is excluded. On the exact five-backup input the [independent replay](review/scan_ambiguity.py) also checks two distinct feasible histories against the retained evidence. It requires the network-isolated disposable restore and produces `ambiguity.txt` with aggregate checks only.

### Existing media references

The [query](media.sql) reads only saved primary, array and canonically bound gallery references. The 22 Dec copy has no gallery table. It compares the literal URL, lowercase path after dropping scheme, host, query and fragment, filename, stem without its final extension, and the ASCII digits in that stem. It checks for a literal listing ID substring in the lowercase path per reference. The [comparison](media.py) consumes the digests in memory, rejects incomplete streams and emits [aggregates](results/media.json). No image access or saved digest index is needed. The ordinary and true-edge-removed comparisons count a link only when both sides have a single candidate after combining all matching keys. The second pass discards ID-bearing paths before building either index. The test measures source-local ID agreement. It cannot verify property identity.

### Private outputs and review

The [verification protocol](VERIFICATION.md) prepares prediction-free CSV forms and scores independent confirmations against the paired decisions. Its lookup and forms stay outside Git. It requires a verified full replay. Blank readings produce no accuracy estimate.

The entire output parent is private. It includes normalized records, positions, geometry probes, historical IDs, URLs and review leads. Never copy a JSONL file, dump, private database export, review queue or unredacted log into a PR. The tracked [results](results) are anonymous aggregates. The raw databases and live pages are not reconstructed from anonymous cells.

* `triage.jsonl` is sorted by conflict, pilot and context priority. Check source, ID, observation, time and reason before manually reopening a question. `street_type_recheck` asks for confirmation where a second data source supports an alternative type. The other `street_type_*` flags describe split or insufficient evidence. No flag changes the road, type or displayed position. `links-review.jsonl` contains possible pairs for independent confirmation, including the observation identities and supporting or missing fields. A `resolve_pin_conflict_first` action holds both sides until the advertised area and point are checked. Neither file is an import format.
* The address tool reads one explicit Sofia property address from stdin to avoid shell history. A complete address is required. Add `--building-id` only for an explicitly supplied ID. Use `--sector retail` or another registered use for a disjoint corroboration test. Without `--osm`, the weaker registry-only branch is labelled with `outline_check: false`. Never use the response as a point or a confirmed match.

```sh
"$PYTHON" -B quality/address.py "$out/refs4.jsonl" \
  --osm "$out/geo-osm.jsonl" --review - --sector retail
```

For offline work use only the commands above. [recheck.py](recheck.py), [catalogue.py](catalogue.py) and [narrative.py](narrative.py) are opt-in sampling programs for future authorized audits. They cannot reproduce a past page after it changes. Check current site conditions, permission, scope and request limits first. Keep each future study in its own private directory and compare on stable observations. No background collection or release is needed to reproduce this study.
