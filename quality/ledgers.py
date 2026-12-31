"""Freeze only the named, completed page-check inputs for one private replay."""
from hashlib import sha256
import json
import os
from pathlib import Path
import sys

from cohorts import read

INPUTS = ("pages", "confirmed", "dates", "cards", "card-check", "validation", "follow-up", "identity",
          "final", "archive-unseen", "building-fields", "new-sales", "materials", "narrative", "layout")


def freeze(source, target):
    if target.resolve().is_relative_to(Path(__file__).resolve().parents[1]):
        raise ValueError("use a new private destination outside the repository")
    target.mkdir(mode=0o700)
    metadata = {}
    for stem in INPUTS:
        path = source / (stem + ".jsonl")
        if not path.exists():
            continue
        if not path.is_file() or path.is_symlink():
            raise ValueError("unexpected ledger input")
        data = path.read_bytes()
        copy = target / path.name
        with copy.open("xb") as file:
            file.write(data)
        metadata[stem] = {"sha256": sha256(data).hexdigest(), "entries": len(read(copy))}
    for stem, info in metadata.items():
        if sha256((source / (stem + ".jsonl")).read_bytes()).hexdigest() != info["sha256"]:
            raise ValueError("ledger changed during the copy")
    return metadata


if __name__ == "__main__":
    os.umask(0o077)
    print(json.dumps(freeze(Path(sys.argv[1]), Path(sys.argv[2])), indent=2, sort_keys=True))
