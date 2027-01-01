#!/bin/sh
# From the backend root. Creates its own marked test database and ignores
# connection settings for the development and production databases.
set -eu
umask 077
python=${PYTHON:-python3}
INGEST_TEST_PYTHON=$("$python" -c 'import sys; print(sys.executable)')
export INGEST_TEST_PYTHON
cid=$(docker run --platform linux/amd64 -d -p 127.0.0.1::5432 \
    -e POSTGRES_DB=ingest_disposable -e POSTGRES_HOST_AUTH_METHOD=trust postgis/postgis:16-3.4)
trap 'docker rm -fv "$cid" >/dev/null' EXIT
trap 'exit 130' INT TERM
attempt=0
until docker exec "$cid" pg_isready -q -h 127.0.0.1 -U postgres -d ingest_disposable; do
    attempt=$((attempt + 1))
    if [ "$attempt" -ge 120 ]; then echo "Test database did not start" >&2; exit 1; fi
    sleep 1
done
docker exec "$cid" psql -X -U postgres -d ingest_disposable -v ON_ERROR_STOP=1 \
    -c "COMMENT ON DATABASE ingest_disposable IS 'geopulse-disposable'"
endpoint=$(docker port "$cid" 5432/tcp)
INGEST_TEST_PORT=${endpoint#127.0.0.1:}
case "$INGEST_TEST_PORT" in
    ""|*[!0-9]*) echo "Expected a single loopback port" >&2; exit 1 ;;
esac
export INGEST_TEST_PORT
export RENTAL_TEST_DATABASE_URL="postgres://postgres@127.0.0.1:$INGEST_TEST_PORT/ingest_disposable?sslmode=disable"
# Both handler and ingestion tests manage their own schema. Run serially.
go test -p 1 -count=1 ./...
