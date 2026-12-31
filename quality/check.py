"""Compare a full private replay with frozen inputs and anonymous results.

Print only logical names on mismatch. Never include a listing, address or point.
"""
import argparse
from hashlib import file_digest
import json
import os
from pathlib import Path

HERE = Path(__file__).resolve().parent


def digest(path):
    if not path.is_file() or path.is_symlink():
        return None
    with path.open("rb") as handle:
        return file_digest(handle, "sha256").hexdigest()


def references(env):
    files = []
    for key, name in (("PBF", "Sofia.osm.pbf"), ("PLACES", "places-v1.jsonl")):
        if env.get(key):
            files.append((name, Path(env[key])))
    if env.get("ARCHIVE"):
        files.extend((name, Path(env["ARCHIVE"]) / name) for name in (
            "manifest.json", "archive_captures.parquet", "historical_listing_observations.parquet"))
    for name, path in files:
        value = digest(path)
        if not value:
            raise SystemExit("Missing or linked reference input " + name)
        yield f"{value}  {name}"


def differences(run, *, expected=HERE):
    for location in (run, run / "checks", run / "results"):
        if not location.is_dir() or location.is_symlink():
            yield "missing or linked replay directory"
            return
    for name in ("snapshots.sha256", "inputs.json", "references.sha256"):
        baseline = digest(expected / "inputs" / name)
        if not baseline or digest(run / name) != baseline:
            yield name
    for name, metadata in json.loads((expected / "inputs/inputs.json").read_text()).items():
        if digest(run / "checks" / (name + ".jsonl")) != metadata["sha256"]:
            yield "checks/" + name
    for manifest in ("queues", "derived"):
        for line in (expected / f"inputs/{manifest}.sha256").read_text().splitlines():
            checksum, name = line.split()
            if digest(run / name) != checksum:
                yield name
    outputs = {path.name for path in (expected / "results").glob("*.json")}
    if not outputs or {path.name for path in (run / "results").glob("*.json")} != outputs:
        yield "result set"
    for name in sorted(outputs):
        baseline = digest(expected / "results" / name)
        if not baseline or digest(run / "results" / name) != baseline:
            yield "results/" + name


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("run", nargs="?", type=Path)
    cli.add_argument("--references", action="store_true", help="fingerprint the optional local reference inputs")
    args = cli.parse_args()
    if args.references:
        for line in references(os.environ):
            print(line)
        raise SystemExit()
    if not args.run:
        cli.error("provide a private output directory")
    failures = list(differences(args.run))
    if failures:
        raise SystemExit("Replay differs in " + ", ".join(failures))
    print("The snapshot and reference manifests, checks, derived inputs, both queues and all results match.")
