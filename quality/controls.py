"""Offline baseline and challenge replay. Uses only synthetic cases.

Run with --baseline to load the six original scrapers from the pinned
repository commit, in a separate Python process. The default tests the
current tree and asserts the integrity of the reviewer's original cases.
"""
from collections import Counter, defaultdict
from hashlib import sha256
from importlib import import_module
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
TRANSFER_FREEZE = "3d2d75447817ddc5744f76e376d41e4c4ad194bc"
BUILDING_FREEZE = "58ce1ca48b15143540582946ce6d2b3e30301da7"
SERVICE_FREEZE = "e57ce5f1b5679dd30fb1cbfd30470f2bdcf64b50"
DATES_FREEZE = "768734457ee7179faa7fc28f7ab47ca7d1f7d309"
BINDING_FREEZE = "924665b0302e29ea034f99ee70ed795de513ff4c"
VISIBILITY_FREEZE = "d2d8a7aefc671f7dac41573189ec5eacdd67a557"
GRAPH_FREEZE = "b70cf05415f3a38d52c7d1d54a8e6edd2537ee5e"
SECONDARY_FREEZE = "18a19346cd815094c224c2566b600d00a7ba5afa"
GALLERY = {
    "availability": (AVAILABILITY_FREEZE, "availability_controls"),
    "terms": (TERMS_FREEZE, "terms_controls"),
    "transfer": (TRANSFER_FREEZE, "transfer_controls"),
    "binding": (BINDING_FREEZE, "binding_controls"),
    "visibility": (VISIBILITY_FREEZE, "visibility_controls"),
    "independent": (VISIBILITY_FREEZE, "visibility_independent"),
    "graph": (GRAPH_FREEZE, "graph_controls"),
    "secondary": (SECONDARY_FREEZE, "secondary_controls"),
    "portals": (SECONDARY_FREEZE, "collector_independent"),
    "cache": (BASE, "cache_controls"),
}
SEAL = "879bca2d12fd3c310f2ec1141e180c2d47d049dd69bbe988b86e83823ee66caa"
CHECKPOINT = {
    "commercial_detail.py": "5edd1509639b9747922bf15b8ee82b848d9e9ec95bf8434b33163bb5c3ee7213",
    "listing_fields.py": "53f01ccf2f7449d311fb3c03c5b8e610dad85cde2105578156ab7df1a0738a13",
    "location_evidence.py": "0be4c2a38c9b7664a8421fecd0088ad2eee402cb16af26b82c9e894960450d35",
}
# These remain false negatives in the original reviewer's scoring.
# The two sentences are valid in isolation, but the enclosing listing
# is a shop. Its storage or restaurant space can be on another floor.
EXPECTED_ABSTENTIONS = {
    ("paragraph-floor", "located-basement", "FN"),
    ("paragraph-floor", "located-ground", "FN"),
}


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
        report.update(sealed_challenge())
    return report


def sealed_challenge():
    fixture = Path(__file__).parent / "review/sealed.py"
    if sha256(fixture.read_bytes()).hexdigest() != SEAL:
        raise ValueError("the sealed cases were changed")
    # The original seal contains a path relative to the reviewer's checkout.
    # Pin the modules first so the same fixture works in a different clone.
    import commercial_detail  # noqa: F401
    import listing_fields  # noqa: F401
    import location_evidence  # noqa: F401
    from review import sealed

    sealed.results.clear()
    sealed.failures.clear()
    sealed.floors()
    sealed.clauses()
    sealed.structured()
    sealed.address()
    return dict(sealed_retest=sealed.results, sealed_failures=sealed.failures, sha256=SEAL)


def first_checkpoint():
    """Recreate the pre-disclosure state, which predates the first feature commit."""
    with tempfile.TemporaryDirectory() as old:
        for name in CHECKPOINT:
            data = subprocess.check_output(["git", "show", f"{FREEZE}:scraper/{name}"], cwd=ROOT)
            (Path(old) / name).write_bytes(data)
        diff = ROOT / "quality/review/first-freeze.diff"
        subprocess.run(["git", "apply", "--unidiff-zero", str(diff)], check=True, cwd=old)
        for name, digest in CHECKPOINT.items():
            if sha256((Path(old) / name).read_bytes()).hexdigest() != digest:
                raise ValueError("checkpoint differs from the original review")
        sys.path.insert(0, old)
        return {**sealed_challenge(), "source": CHECKPOINT}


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
            modules = ("recovery", "scrape_address", "listing_fields", "commercial_detail",
                       "location_evidence", "gallery")
            if family in ("secondary", "portals"):
                modules += ("scrape_bgproperties", "scrape_home2u", "scrape_imoti", "scrape_imot")
            elif family == "cache":
                modules = ("recovery", "scrape_address")
            for name in modules:
                path = f"scraper/{name}.py"
                revision = GALLERY[family][0]
                data = subprocess.check_output(["git", "show", f"{revision}:{path}"], cwd=ROOT)
                (Path(old) / Path(path).name).write_bytes(data)
            sys.path.insert(0, old)
        else:
            sys.path.insert(0, str(ROOT / "scraper"))
        evaluate = import_module("review." + GALLERY[family][1]).evaluate
        counts = evaluate()
    # The graph suite includes one valid building in the context of a
    # previous meeting. A meeting point is unsafe to release as the unit.
    expected_misses = {"meeting_FN": 1} if family == "graph" else {}
    failures = [k for k in counts if k.split("_")[-1] in ("FP", "FN", "wrong")
                and counts[k] != expected_misses.get(k, 0)]
    return {family: counts, "failures": failures}


if __name__ == "__main__":
    options = ["--" + family + suffix for family in GALLERY for suffix in ("", "-freeze")]
    allowed = ["--baseline", "--first-freeze", "--context-freeze", "--context", *options]
    if len(sys.argv) > 2 or (len(sys.argv) == 2 and sys.argv[1] not in allowed):
        raise SystemExit("use no arguments or one of " + ", ".join(allowed))
    if sys.argv[1:] == ["--first-freeze"]:
        print(json.dumps(first_checkpoint(), indent=2, sort_keys=True))
        raise SystemExit(0)
    if len(sys.argv) == 2 and sys.argv[1] in options:
        result = gallery_cases(sys.argv[1][2:].split("-")[0], sys.argv[1].endswith("-freeze"))
    elif sys.argv[1:] in (["--context-freeze"], ["--context"]):
        result = context_cases(sys.argv[1] == "--context-freeze")
    else:
        result = baseline() if sys.argv[1:] else run(ROOT / "scraper")
    print(json.dumps(result, indent=2, sort_keys=True))
    if "sealed_failures" in result and set(map(tuple, result["sealed_failures"])) != EXPECTED_ABSTENTIONS:
        raise SystemExit("sealed results changed, inspect the individual failures")
    if (len(sys.argv) == 1 or (sys.argv[1] != "--baseline" and not sys.argv[1].endswith("-freeze"))) and result["failures"]:
        raise SystemExit("failed stress checks")
