#!/usr/bin/env bash
# Offline by default. Does not read credentials or make portal requests.
set -euo pipefail
python=${PYTHON:-python3}
case ${1:-} in
    --scores) exec "$python" -B quality/metrics.py --check ;;
    "") ;;
    *) echo 'Usage: quality/verify.sh [--scores]' >&2; exit 2 ;;
esac
"$python" -B quality/metrics.py --check
"$python" -B quality/regressions.py --check
"$python" -B -m unittest discover -s quality -p 'test_*.py'
"$python" -B -m unittest discover -s scraper -p 'test_*.py'
