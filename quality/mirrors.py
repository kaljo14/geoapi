"""Compare old backup copies without importing SQL or exporting any record."""
import argparse
from hashlib import file_digest, sha256
import json
from pathlib import Path
import subprocess

LEGACY = ("adres_locations", "bgproperties_locations", "retail_listings")
COLLECTOR = ("ingestion_runs", "offer_observations", "offers", "offer_events")
EXPECTED = Path(__file__).parent / "inputs/optional-copies.json"


def copy_sets(data, tables):
    """Retain the schema and an order-independent multiset fingerprint per table."""
    found = {}
    name = None
    for line in data.splitlines():
        if line.startswith(b"COPY public.") and line.endswith(b") FROM stdin;"):
            if name is not None:
                raise ValueError("incomplete COPY")
            name = line.split()[1].decode("ascii").removeprefix("public.")
            if name in found or name not in tables:
                raise ValueError("unexpected COPY table")
            header = line
            digests = []
        elif name and line == b"\\.":
            grouped = sha256(header)
            for entry in sorted(digests):
                grouped.update(entry)
            found[name] = (len(digests), grouped.digest())
            name = None
        elif name:
            digests.append(sha256(line).digest())
    if name:
        raise ValueError("incomplete COPY")
    return found


def inspect(path, tables):
    if path.is_symlink() or not path.is_file() or "," in str(path.resolve()):
        raise ValueError("expected an ordinary backup file")
    with path.open("rb") as stream:
        digest = file_digest(stream, "sha256").hexdigest()
    mount = f"type=bind,src={path.resolve()},dst=/input.dump,readonly"
    command = ["docker", "run", "--rm", "--pull=never", "--platform", "linux/amd64", "--network", "none",
               "--read-only", "--entrypoint", "pg_restore", "--mount", mount, "postgis/postgis:18-3.6",
               "--data-only", "--file=-", "--schema=public"]
    for table in tables:
        command.extend(["--table", table])
    result = subprocess.run([*command, "/input.dump"], capture_output=True, timeout=90)
    if result.returncode:
        # Never compare even a seemingly complete prefix of a broken archive.
        if b"could not read from input file: end of file" in result.stderr:
            return dict(sha256=digest, outcome="excluded_unexpected_eof"), {}
        raise ValueError("backup reader failed, check the local image and dump")
    return dict(sha256=digest, outcome="read"), copy_sets(result.stdout, tables)


def compare(latest, mirror, extra):
    report = {}
    expected = {}
    for key, path, tables in (("latest", latest, LEGACY), ("mirror", mirror, COLLECTOR)):
        meta, reference = inspect(path, tables)
        if set(reference) != set(tables):
            raise ValueError("missing reference table")
        expected.update(reference)
        report[key] = dict(meta, rows={k: v[0] for k, v in reference.items()})
    comparisons = []
    for path in extra:
        meta, candidate = inspect(path, LEGACY + COLLECTOR)
        if candidate:
            meta["identical"] = sorted(k for k in candidate if candidate[k] == expected[k])
            meta["different"] = sorted(k for k in candidate if candidate[k] != expected[k])
        elif meta["outcome"] == "read":
            raise ValueError("no selected data")
        comparisons.append(meta)
    report["copies_in_argument_order"] = comparisons
    return report


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("latest", type=Path)
    cli.add_argument("mirror", type=Path)
    cli.add_argument("extra", nargs="+", type=Path)
    cli.add_argument("--check", action="store_true")
    args = cli.parse_args()
    result = compare(args.latest, args.mirror, args.extra)
    if args.check:
        if result != json.loads(EXPECTED.read_text()):
            raise SystemExit("optional input or table comparison changed")
        print("Additional backup comparison reproduced.")
    else:
        print(json.dumps(result, indent=2, sort_keys=True))
