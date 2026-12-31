"""Compare a full private replay with frozen inputs and anonymous results.

Print only logical names on mismatch. Never include a listing, address or point.
"""
import argparse
from hashlib import file_digest
import json
from pathlib import Path

HERE = Path(__file__).resolve().parent


def digest(path):
    if not path.is_file() or path.is_symlink():
        return None
    with path.open("rb") as handle:
        return file_digest(handle, "sha256").hexdigest()


def differences(run, *, expected=HERE):
    for name in ("snapshots.sha256", "inputs.json"):
        if digest(run / name) != digest(expected / "inputs" / name):
            yield name
    for name, metadata in json.loads((expected / "inputs/inputs.json").read_text()).items():
        if digest(run / "checks" / (name + ".jsonl")) != metadata["sha256"]:
            yield "checks/" + name
    for line in (expected / "inputs/queues.sha256").read_text().splitlines():
        checksum, name = line.split()
        if digest(run / name) != checksum:
            yield name
    outputs = {path.name for path in (expected / "results").glob("*.json")}
    if not outputs or {path.name for path in (run / "results").glob("*.json")} != outputs:
        yield "result set"
    for name in sorted(outputs):
        if digest(run / "results" / name) != digest(expected / "results" / name):
            yield "results/" + name


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("run", type=Path)
    failures = list(differences(cli.parse_args().run))
    if failures:
        raise SystemExit("Replay differs in " + ", ".join(failures))
    print("The snapshot manifest, check inputs, both private queues and all aggregate results match.")
