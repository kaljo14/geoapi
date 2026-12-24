#!/bin/sh
# Run from the backend root. Only a fresh, marked test database receives writes.
set -eu
id=$(docker run --rm --pull=never -d -p 127.0.0.1::5432 \
  -e POSTGRES_DB=business_refresh_disposable -e POSTGRES_HOST_AUTH_METHOD=trust postgis/postgis:18-3.6)
trap 'docker stop "$id" >/dev/null' EXIT
attempt=0
until docker exec "$id" pg_isready -h 127.0.0.1 -U postgres -d business_refresh_disposable >/dev/null; do
  attempt=$((attempt + 1))
  if [ "$attempt" -ge 60 ]; then docker logs "$id"; exit 1; fi
  sleep 1
done
docker exec "$id" psql -U postgres -d business_refresh_disposable -v ON_ERROR_STOP=1 \
  -c "COMMENT ON DATABASE business_refresh_disposable IS 'business-refresh-disposable'"
port=$(docker port "$id" 5432/tcp | cut -d: -f2)
BUSINESS_REFRESH_TEST_PORT="$port" go test -count=1 -v ./cmd/business-refresh
