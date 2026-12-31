"""Reproduce the synthetic challenge matrix without a database or portal."""
import argparse
import json
import subprocess
import sys
from pathlib import Path

from controls import AVAILABILITY_FREEZE, BASE, BINDING_FREEZE, FREEZE, TERMS_FREEZE, TRANSFER_FREEZE, VISIBILITY_FREEZE
from metrics import render

HERE = Path(__file__).resolve().parent


def controls(*options):
    # Isolate imports. Modules with the same names come from different
    # versions on the two sides of a comparison.
    return json.loads(subprocess.check_output([sys.executable, "-B", str(HERE / "controls.py"), *options]))


def run():
    current = controls()
    initial = controls("--first-freeze")
    old = controls("--baseline")
    result = {
        "common": {"revision": BASE, "before": old["stress"],
                   "after": {k: current["stress"][k] for k in old["stress"]}},
        "new_fields_only": {k: v for k, v in current["stress"].items() if k not in old["stress"]},
        "reviewer": {"fixture": current["sha256"], "source": initial["source"],
                     "before": initial["sealed_retest"], "after": current["sealed_retest"],
                     "abstentions": current["sealed_failures"]},
    }
    for name, revision in [("context", FREEZE), ("availability", AVAILABILITY_FREEZE),
                           ("terms", TERMS_FREEZE), ("transfer", TRANSFER_FREEZE), ("binding", BINDING_FREEZE),
                           ("visibility", VISIBILITY_FREEZE)]:
        result[name] = {"revision": revision, "before": controls("--" + name + "-freeze")[name],
                        "after": controls("--" + name)[name]}
    return result


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--check", action="store_true", help="compare against the tracked confusion matrices")
    if cli.parse_args().check:
        if run() != json.loads((HERE / "results/regressions.json").read_text()):
            raise SystemExit("synthetic challenge matrix mismatch")
        print("Original, sealed, intermediate and current parser results reproduced.")
    else:
        print(render(run()), end="")
