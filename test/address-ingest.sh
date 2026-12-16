#!/bin/sh
# From the backend root. One disposable PostGIS instance per test run.
set -eu
python=${PYTHON:-"$PWD/scraper/.venv/bin/python"}
"$python" -B -m unittest discover -s scraper -p test_address.py
container=$(docker run -d --platform linux/amd64 -p 127.0.0.1::5432 \
  -e POSTGRES_DB=ingest_disposable -e POSTGRES_HOST_AUTH_METHOD=trust postgis/postgis:16-3.4)
trap 'docker rm -fv "$container" >/dev/null' EXIT
port=$(docker port "$container" 5432/tcp | cut -d: -f2)
attempt=0
until docker exec "$container" pg_isready -h 127.0.0.1 -U postgres -d ingest_disposable >/dev/null; do
  attempt=$((attempt + 1))
  if [ "$attempt" -ge 60 ]; then docker logs "$container"; exit 1; fi
  sleep 1
done
docker exec "$container" psql -U postgres -d ingest_disposable -v ON_ERROR_STOP=1 \
  -c "COMMENT ON DATABASE ingest_disposable IS 'geopulse-disposable'"
INGEST_TEST_PORT="$port" INGEST_TEST_PYTHON="$python" go test -count=1 -v ./cmd/ingest
