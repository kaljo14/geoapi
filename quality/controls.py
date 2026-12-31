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
FREEZE = "23e7e87de6ea7c7ed4957d7509f86468bc5fb18d"
AVAILABILITY_FREEZE = "886fbd3f4b659c1d5a02903017a50a951c4dc103"
TERMS_FREEZE = "499aa4be5c809bf8e54bc0384961fa92af9069d0"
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


def context_cases(frozen=False):
    """Same qualifiers at the holdout freeze and after hardening."""
    from review import context

    tally = Counter()
    errors = []

    def check(name, got, want):
        if want is None:
            answer = "TN" if got is None else "FP"
        elif got is None:
            answer = "FN"
        else:
            answer = "TP" if got == want and type(got) is type(want) else "wrong"
        tally[answer] += 1
        if answer not in ("TP", "TN"):
            errors.append(name)

    with tempfile.TemporaryDirectory() as old:
        if frozen:
            for path in ("scraper/listing_fields.py", "scraper/commercial_detail.py", "quality/cues.py"):
                data = subprocess.check_output(["git", "show", f"{FREEZE}:{path}"], cwd=ROOT)
                (Path(old) / Path(path).name).write_bytes(data)
            sys.path.insert(0, old)
        else:
            sys.path.insert(0, str(ROOT / "scraper"))
        context.exercise(check)
    return {"context": tally, "failures": errors}


def gallery_cases(family, frozen=False):
    with tempfile.TemporaryDirectory() as old:
        if frozen:
            for name in ("recovery", "scrape_address", "listing_fields", "commercial_detail",
                         "location_evidence", "gallery"):
                path = f"scraper/{name}.py"
                revision = AVAILABILITY_FREEZE if family == "availability" else TERMS_FREEZE
                data = subprocess.check_output(["git", "show", f"{revision}:{path}"], cwd=ROOT)
                (Path(old) / Path(path).name).write_bytes(data)
            sys.path.insert(0, old)
        else:
            sys.path.insert(0, str(ROOT / "scraper"))
        if family == "availability":
            from review.availability_controls import evaluate
        else:
            from review.terms_controls import evaluate

        counts = evaluate()
    return {family: counts,
            "failures": [k for k in counts if k.endswith(("_FP", "_FN")) and counts[k]]}


if __name__ == "__main__":
    if sys.argv[1:] not in ([], ["--baseline"], ["--context-freeze"], ["--context"],
                            ["--availability-freeze"], ["--availability"], ["--terms-freeze"], ["--terms"]):
        raise SystemExit("use --baseline, --context[-freeze], --availability[-freeze], --terms[-freeze] or no arguments")
    if sys.argv[1:] in (["--availability-freeze"], ["--availability"], ["--terms-freeze"], ["--terms"]):
        result = gallery_cases(sys.argv[1][2:].split("-")[0], sys.argv[1].endswith("-freeze"))
    elif sys.argv[1:] in (["--context-freeze"], ["--context"]):
        result = context_cases(sys.argv[1] == "--context-freeze")
    else:
        result = baseline() if sys.argv[1:] else run(ROOT / "scraper")
    print(json.dumps(result, indent=2, sort_keys=True))
    if sys.argv[1:] in ([], ["--context"], ["--availability"], ["--terms"]) and (
            result["failures"] or result.get("sealed_failures")):
        raise SystemExit("failed stress checks")
