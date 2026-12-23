"""Run a serial, robots-aware audit. Input is source|id|url. No page content is saved."""
from collections import Counter
import json
import re
import sys
import httpx
from gallery import AGENT, Reader, PORTALS
from location_evidence import evidence


def audit(lines, previous=()):
    seen = set()
    completed = Counter()
    for entry in previous:
        row = json.loads(entry)
        key = (row["source"], row["id"])
        if key not in seen and row["category"] != "unavailable":
            completed[row["source"]] += 1
        seen.add(key)
    root, encoding = PORTALS["imot"]
    with httpx.Client(headers={"User-Agent": AGENT}, timeout=8, trust_env=False) as client:
        reader = Reader(client, root=root, encoding=encoding)
        reader.delays = ()
        for line in lines:
            source, key, url = line.strip().split("|")
            if completed[source] >= 100 or (source, key) in seen:
                continue
            seen.add((source, key))
            op = {"imot": "2", "imot_sale": "1"}[source]
            if not key.isdecimal() or not re.fullmatch(r"https://www\.imot\.bg/obiava-" + op + "[a-z]" + key + r"-[a-z0-9-]+", url):
                raise ValueError("invalid listing identity")
            try:
                info = evidence(reader.fetch(url), url)
                category = info["category"]
            except ValueError as exc:
                if str(exc) not in ("HTTP 404", "HTTP 410", "HTTP 301", "HTTP 302", "unexpected property page"):
                    raise
                category = "unavailable"
            if category != "unavailable":
                completed[source] += 1
            print(json.dumps(dict(source=source, id=key, category=category,
                                  url_hint=bool(re.search(r"-(ul|bul|bl|pl)-", url)))), flush=True)


if __name__ == "__main__":
    if len(sys.argv) > 1:
        with open(sys.argv[1]) as prior:
            audit(sys.stdin, prior)
    else:
        audit(sys.stdin)
