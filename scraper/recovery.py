"""Bounded recovery within a single source's collection lock."""
import json
import os
from pathlib import Path
import sys
import time
from datetime import datetime, timezone


class Recoverable(ValueError):
    """Only transport failures and verified catalogue movement can be retried."""


def progress(state, completed=0, total=0):
    print(f"scan-progress {state} {completed} {total}", file=sys.stderr, flush=True)


def collect(operation, source, sleep=time.sleep, clock=time.monotonic):
    directory = os.getenv("SALES_CHECKPOINT_DIR")
    if not directory:
        return operation(None)
    cache = Path(directory) / source
    cache.mkdir(mode=0o700, parents=True, exist_ok=True)
    deadline = clock() + 85 * 60
    for delay in (600, 1800, None):
        try:
            return operation(cache)
        except Recoverable as error:
            print(f"{source} interrupted: {error}", file=sys.stderr)
            if delay is None or clock() + delay >= deadline:
                raise
            progress("waiting", delay // 60)
            sleep(delay)
            progress("recovering")


def start(cache, name):
    now = datetime.now(timezone.utc)
    marker = cache / (name + ".start")
    if marker.exists():
        observed = datetime.fromisoformat(marker.read_text())
        if 0 <= (now - observed).total_seconds() < 7200:
            return observed.isoformat()
    marker.write_text(now.isoformat())
    return now.isoformat()


def checkpoint(path, observed, read, fresh=False):
    if not fresh and path.exists() and path.stat().st_mtime >= datetime.fromisoformat(observed).timestamp():
        return json.loads(path.read_text())
    data = read()
    temp = path.with_name(path.name + '.tmp')
    temp.write_text(json.dumps(data, ensure_ascii=False))
    temp.replace(path)
    return data
