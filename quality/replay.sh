#!/usr/bin/env bash
# From the backend root. Trusted pg_dump custom-format inputs only.
# No production connection, host port, portal request or persistent database.
set -euo pipefail
umask 077
if [[ $# != 2 && $# != 4 && $# != 6 ]]; then
    echo 'Usage: quality/replay.sh NEW_PRIVATE_DIRECTORY LATEST_DUMP [EARLY_DUMP PRIOR_DUMP [ORIGIN_DUMP MIRROR_DUMP]]' >&2
    exit 2
fi
python=${PYTHON:-python3}
absolute_path() { "$python" -c 'from pathlib import Path; import sys; print(Path(sys.argv[1]).resolve())' "$1"; }
out=$(absolute_path "$1")
repo=$(absolute_path .)
if [[ ! -f quality/snapshot.sql || "$out/" == "$repo/"* ]]; then
    echo 'Run from the worktree root and keep the output outside it.' >&2
    exit 2
fi
mkdir -m 700 "$out"
"$python" -B quality/check.py --references > "$out/references.sha256"
if [[ -n "${LEDGERS:-}" ]]; then
    "$python" -B quality/ledgers.py "$LEDGERS" "$out/checks" > "$out/inputs.json"
    LEDGERS="$out/checks"
fi
dbs=(quality)
if [[ $# -ge 4 ]]; then dbs+=(early prior); fi
if [[ $# == 6 ]]; then dbs+=(origin mirror); fi
mounts=()
args=()
shift
for db in "${dbs[@]}"; do
    file=$(absolute_path "$1")
    shift
    [[ -s "$file" && -f "$file" ]]
    mounts+=(--mount "type=bind,source=$file,target=/$db.dump,readonly")
    "$python" -c 'import hashlib,sys; print(sys.argv[2],hashlib.file_digest(open(sys.argv[1],"rb"),"sha256").hexdigest())' "$file" "$db" >> "$out/snapshots.sha256"
    if [[ "$db" != quality ]]; then args+=("--$db" "$out/$db.v2.jsonl"); fi
done
cid=
remove_private_restore() {
    if [[ -n "$cid" ]]; then docker rm -fv "$cid" >/dev/null; fi
}
trap remove_private_restore EXIT
trap 'exit 130' INT TERM
cid=$(docker run --network none --platform linux/amd64 --shm-size=512m -d \
    -e POSTGRES_DB=quality -e POSTGRES_HOST_AUTH_METHOD=trust "${mounts[@]}" \
    postgis/postgis:18-3.6 postgres -c listen_addresses='' -c max_parallel_workers_per_gather=1 \
    -c shared_buffers=256MB -c maintenance_work_mem=192MB)
for ((i=0;i<180;i++)); do
    if docker logs "$cid" 2>&1 | grep 'PostgreSQL init process complete' >/dev/null &&
        docker exec "$cid" pg_isready -q -U postgres -d quality; then break; fi
    sleep 1
done
if [[ $i -eq 180 ]]; then echo 'PostGIS startup timed out' >&2; exit 1; fi
query_db() {
    local db=$1
    shift
    docker exec -i "$cid" psql -XqAt -U postgres -d "$db" -v ON_ERROR_STOP=1 "$@"
}
clue=$(cat internal/handler/market_street_clue.sql)
for db in "${dbs[@]}"; do
    echo "Restoring $db in a network-isolated container" >&2
    if [[ "$db" != quality ]]; then
        docker exec "$cid" createdb -U postgres "$db"
        query_db "$db" -c 'CREATE EXTENSION IF NOT EXISTS postgis'
    fi
    docker exec "$cid" pg_restore -l "/$db.dump" > "$out/$db.toc"
    awk -v db="$db" '
        /MATERIALIZED VIEW DATA/ { next }
        /TABLE DATA/ && !/public (ingestion_runs|sources|offers|offer_events|offer_observations|scan_reused_observations|cadastre_[a-z_]+|sofiaplan_neighborhoods|sofiaplan_census_addresses|schema_migrations|listing_location_[a-z_]+|rental_reviews|adres_locations|address_baseline|bgproperties_baseline|bgproperties_locations|offer_galleries|retail_listings) / { next }
        /TABLE DATA/ && db!="quality" && /public (cadastre_buildings|cadastre_units|sofiaplan_census_addresses|rental_reviews|retail_listings) / { next }
        {print}' "$out/$db.toc" > "$out/$db.needed"
    docker cp "$out/$db.needed" "$cid:/$db.needed"
    docker exec "$cid" pg_restore --exit-on-error --no-owner --no-acl -U postgres -d "$db" \
        --jobs 3 --schema=public --use-list="/$db.needed" "/$db.dump" > "$out/$db.restore" 2>&1 ||
        { echo "See $out/$db.restore" >&2; exit 1; }
    # Immediately after restore the planner can combine a spatial probe
    # with a full dataset-key scan once per census point. Collect statistics
    # first so the single-row current dataset is correctly costed.
    query_db "$db" -c 'ANALYZE offers; ANALYZE offer_observations; ANALYZE ingestion_runs; ANALYZE sofiaplan_neighborhoods;'
    if [[ "$db" == quality ]]; then
        query_db quality -c 'ANALYZE cadastre_current; ANALYZE cadastre_buildings; ANALYZE cadastre_units; ANALYZE sofiaplan_census_addresses; ANALYZE scan_reused_observations;'
    fi
    query_db "$db" -v clue="$clue" < quality/snapshot.sql > "$out/$db.v2.jsonl"
    query_db "$db" < quality/review/reproduce.sql > "$out/$db.reviewer.txt"
    case "$db" in
        quality|early|prior)
            "$python" -B quality/continuity.py --sql "$out/$db.v2.jsonl" |
                query_db "$db" > "$out/$db.continuity.jsonl" ;;
    esac
done
query_db quality < quality/review/availability.sql > "$out/availability.txt"
query_db quality < quality/reference.sql > "$out/refs4.jsonl"
query_db quality < quality/health.sql > "$out/health.jsonl"
query_db quality -v clue="$clue" < quality/timeline.sql > "$out/timeline.jsonl"
if [[ -n "${PBF:-}" ]]; then
    "$python" -B quality/osm.py "$PBF" "$out/quality.v2.jsonl" |
        query_db quality > "$out/geo-osm.jsonl"
    args+=(--osm "$out/geo-osm.jsonl")
    "$python" -B quality/roadcheck.py --sql "$PBF" ${PLACES:+--places "$PLACES"} |
        query_db quality > "$out/road-types.jsonl"
fi
if [[ -n "${PLACES:-}" ]]; then
    "$python" -B quality/overture.py --sql "$PLACES" | query_db quality > "$out/places-anchors.jsonl"
    args+=(--places "$out/places-anchors.jsonl")
fi
if [[ -n "${LEDGERS:-}" ]]; then
    args+=(--ledgers "$LEDGERS")
    for pass in confirmed validation follow-up identity final; do
        if [[ -s "$LEDGERS/$pass.jsonl" ]]; then
            "$python" -B quality/projection.py "$out/quality.v2.jsonl" "$LEDGERS/$pass.jsonl" |
                query_db quality > "$out/worker-$pass.jsonl"
        fi
    done
    if [[ -s "$LEDGERS/follow-up.jsonl" ]]; then
        "$python" -B quality/projection.py "$out/quality.v2.jsonl" "$LEDGERS" |
            query_db quality > "$out/worker-latest.jsonl"
    fi
    if [[ -n "${ARCHIVE:-}" && -s "$LEDGERS/new-sales.jsonl" ]]; then
        args+=(--archive "$ARCHIVE")
        "$python" -B quality/projection.py "$out/quality.v2.jsonl" "$LEDGERS" "$ARCHIVE" |
            query_db quality > "$out/worker-combined.jsonl"
    fi
fi
"$python" -B quality/study.py "$out/quality.v2.jsonl" "$out/refs4.jsonl" "$out/results" \
    --health "$out/health.jsonl" --timeline "$out/timeline.jsonl" ${args[@]+"${args[@]}"}
# Compare independent last-seen checkpoints and known absences with
# retained run arrays. Stream the full row fingerprints, never store them.
for db in "${dbs[@]}"; do
    case "$db" in
        quality|early|prior)
            printf '["backup","%s"]\n' "$db"
            query_db "$db" < quality/membership.sql ;;
    esac
done | "$python" -B quality/membership.py "$out" ${ARCHIVE:+--archive "$ARCHIVE"} > "$out/results/membership.json"
# Saved references and URL-matched galleries only. Compare the keys in
# memory so private digests never become a second persistent collection.
for db in "${dbs[@]}"; do
    case "$db" in
        quality|early|prior)
            printf '["backup","%s"]\n' "$db"
            "$python" -B quality/media.py --sql "$out/$db.v2.jsonl" | query_db "$db"
            printf '["end"]\n' ;;
    esac
done | "$python" -B quality/media.py "$out" > "$out/results/media.json"
if cmp -s "$out/snapshots.sha256" quality/inputs/snapshots.sha256; then
    "$python" -B quality/review/scan_ambiguity.py --container "$cid" > "$out/ambiguity.txt"
fi
query_db quality < quality/legacy.sql | "$python" -m json.tool --sort-keys --indent 2 > "$out/results/legacy.json"
"$python" -B quality/continuity.py "$out" > "$out/results/continuity.json"
if [[ -f "$out/road-types.jsonl" ]]; then
    "$python" -B quality/roadcheck.py --report "$out" > "$out/results/road-types.json"
fi
"$python" -B quality/upgrade.py "$out/quality.v2.jsonl" | query_db quality |
    "$python" -m json.tool --sort-keys --indent 2 > "$out/results/upgrade.json"
query_db quality < quality/units.sql | "$python" -B quality/units.py > "$out/results/units.json"
if [[ -n "${PLACES:-}" ]]; then
    "$python" -B quality/overture.py --summary "$PLACES" > "$out/results/places.json"
fi
if [[ -n "${ARCHIVE:-}" ]]; then
    audit=("$python" -B quality/archives.py "$ARCHIVE" "$out/quality.v2.jsonl")
    "${audit[@]}" --sql | query_db quality > "$out/archives.jsonl"
    if [[ -n "${LEDGERS:-}" && -s "$LEDGERS/follow-up.jsonl" ]]; then audit+=(--ledgers "$LEDGERS"); fi
    "${audit[@]}" --street-results "$out/archives.jsonl" > "$out/results/archives.json"
fi
if [[ -n "${FRONTEND:-}" ]]; then
    "$python" -B quality/edges.py | query_db quality > "$out/edges.json"
    for db in quality early prior; do
        if [[ -s "$out/$db.v2.jsonl" ]]; then
            "$python" -B quality/pins.py "$out/$db.v2.jsonl" | query_db "$db" > "$out/$db.pins.json"
        fi
    done
    if [[ "${PIN_TIMINGS:-}" == 1 ]]; then
        "$python" -B quality/pins.py "$out/quality.v2.jsonl" --timings | query_db quality > "$out/pin-timings.txt"
    fi
    "$python" -B quality/maps.py "$out" "$FRONTEND" > "$out/results/maps.json"
fi
if [[ -n "${LEDGERS:-}" ]]; then
    "$python" -B quality/followup.py "$out" "$LEDGERS" > "$out/results/followup.json"
    if [[ -s "$LEDGERS/follow-up.jsonl" ]]; then
        "$python" -B quality/attributes.py "$out/quality.v2.jsonl" "$LEDGERS" ${ARCHIVE:+"$ARCHIVE"} > "$out/results/attributes.json"
        triage=("$python" -B quality/triage.py "$out" --ledgers "$LEDGERS")
        if [[ -s "$out/worker-combined.jsonl" ]]; then triage+=(--archive "$ARCHIVE"); fi
        "${triage[@]}" > "$out/results/triage.json"
    fi
fi
"$python" -B quality/reading.py > "$out/results/reading.json"
if [[ -n "${LEDGERS:-}" ]]; then
    "$python" -B quality/regressions.py > "$out/results/regressions.json"
    "$python" -B quality/releases.py | query_db quality |
        "$python" -B quality/releases.py --summary > "$out/results/releases.json"
fi
"$python" -B quality/check.py --references | cmp - "$out/references.sha256" || {
    echo 'Reference input changed during replay.' >&2
    exit 1
}
echo "Aggregates are in $out/results. Keep the parent directory private." >&2
