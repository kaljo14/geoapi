"""Combine disjoint page cohorts without inflating comparisons by repeat visits."""
from datetime import datetime

from archives import release, selection
from attributes import building_checks, material_checks, new_sales
from cohorts import final_validation, identity_audit, read
from study import bind, latest_checks


def combine(primary, revisits, *, repeat):
    """Keep failures. Late failed attempts must suppress earlier successes."""
    for k, item in revisits.items():
        if repeat != (k in primary):
            raise ValueError("unexpected page overlap")
        if repeat and (datetime.fromisoformat(item["checked_at"]) <= datetime.fromisoformat(primary[k]["checked_at"])
                       or item["obs_id"] != primary[k]["obs_id"]):
            raise ValueError("unmatched or out-of-order repeated page")
        primary[k] = item


def checked(rows, directory, archive):
    primary = latest_checks(rows, directory)
    history, _ = release(archive)
    for stem, groups, repeat in (
        ("identity", identity_audit(rows, directory), True),
        ("final", final_validation(rows, directory), False),
        ("archive-unseen", selection(history, rows, directory), False),
        ("building-fields", building_checks(rows, directory), True),
        ("new-sales", new_sales(rows, directory), False),
    ):
        records = bind(rows, read(directory / (stem + ".jsonl")), groups=groups, require_panel=True)
        combine(primary, records, repeat=repeat)
    if (directory / "materials.jsonl").exists():
        checks = bind(rows, read(directory / "materials.jsonl"), groups=material_checks(rows, directory),
                      require_panel=True)
        combine(primary, checks, repeat=True)
    return primary
