"""Offline baseline and challenge replay. Uses only synthetic cases.

Run with --baseline to load the six original scrapers from the pinned
repository commit, in a separate Python process. The default tests the
current tree and asserts the integrity of the reviewer's original cases.
"""
from collections import Counter, defaultdict
from hashlib import sha256
import json
from pathlib import Path
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]
BASE = "d9bda14cbb1a2cc40221ff2ff4d13afca195f0dc"
SEAL = "879bca2d12fd3c310f2ec1141e180c2d47d049dd69bbe988b86e83823ee66caa"


def run(path, current=True):
    sys.path.insert(0, str(path))
    from review import stress

    results = defaultdict(Counter)
    failures = []

    def check(name, got, want=None):
        family = name.partition("-")[0]
        if family == "imoti":
            # A positive here is a merge between two portal identities.
            got, want = (True if got == 1 else None), (True if want == 1 else None)
        if want == "unknown":
            want = None
        if got == "unknown":
            got = None
        if want is None:
            decision = "TN" if got is None else "FP"
        elif got is None:
            decision = "FN"
        elif type(got) is type(want) and got == want:
            decision = "TP"
        else:
            decision = "wrong"
        results[family][decision] += 1
        if decision in ("FP", "FN", "wrong"):
            failures.append(name)
    stress.exercise(check, current)
    report = {"stress": results, "failures": failures}
    if current:
        fixture = Path(__file__).parent / "review/sealed.py"
        if sha256(fixture.read_bytes()).hexdigest() != SEAL:
            raise ValueError("the sealed cases were changed")
        from review import sealed

        sealed.results.clear()
        sealed.failures.clear()
        sealed.floors()
        sealed.clauses()
        sealed.structured()
        sealed.address()
        report.update(sealed_retest=sealed.results, sealed_failures=sealed.failures, sha256=SEAL)
    return report


def baseline():
    names = ("recovery", "scrape_address", "scrape_imoti", "scrape_imot",
             "scrape_home2u", "scrape_bgproperties", "location_evidence")
    with tempfile.TemporaryDirectory() as old:
        for name in names:
            data = subprocess.check_output(["git", "show", f"{BASE}:scraper/{name}.py"], cwd=ROOT)
            (Path(old) / (name + ".py")).write_bytes(data)
        return run(old, current=False)


if __name__ == "__main__":
    if sys.argv[1:] not in ([], ["--baseline"]):
        raise SystemExit("use --baseline or no arguments")
    result = baseline() if sys.argv[1:] else run(ROOT / "scraper")
    print(json.dumps(result, indent=2, sort_keys=True))
    if not sys.argv[1:] and (result["failures"] or result["sealed_failures"]):
        raise SystemExit("failed stress checks")
