"""Reconcile manifests before scoring historical commercial scans."""
from collections import Counter, defaultdict
import json
from pathlib import Path

from cohorts import key
from metrics import BINARY, VAT


def health(path):
    head, *runs = [json.loads(line) for line in Path(path).read_text().splitlines()]
    result, eligible = {}, set()
    for name in sorted({r["source"] for r in runs}):
        rows = [r for r in runs if r["source"] == name]
        success = [r for r in rows if r["state"] == "complete"]
        sound = [r for r in success if r["reconciled"]]
        for r in sound:
            if (r["source"], r["observed"]) in eligible:
                raise ValueError("ambiguous scan timestamp")
            eligible.add((r["source"], r["observed"]))
        result[name] = {
            "attempts": len(rows), "completed": len(success), "reconciled": len(sound),
            "latest": rows[-1]["state"], "latest_attempt": rows[-1]["at"],
            "last_good": sound[-1]["observed"] if sound else None,
            "deficit": sum(r["manifest"] - (r["unique"] or 0) for r in success),
            "failure_reasons": Counter(r["reason"] for r in rows if r["state"] == "failed"),
            "references": sum(r["reused"] or 0 for r in sound),
        }
    return {"scope": head, "city": result}, eligible


def timeline(path, sound, latest, details, *, recovered=None):
    """Actual ungrouped observation membership, with no inference about old text.

    The exact observation ID is stricter than same URL/same ID. A later
    label can be compared on that intersection. It is not a historical edit.
    """
    scans, ids = defaultdict(Counter), set()
    current = {key(r): r["obs_id"] for r in latest}
    with Path(path).open(encoding="utf-8") as file:
        for line in file:
            source, external, obs, kind, _, _, floor, vat, clue, clocks = json.loads(line)
            if recovered is not None:
                # Use only the independently reconstructed run sets. Direct
                # observations also occur in the raw timeline, so never add
                # these arrays to its clocks.
                clocks = [stamp for (name, stamp), members in recovered.items()
                          if source == name and obs in members]
            target = source, external
            present = current.get(target) == obs
            paired = details.get(target) if present else None
            if paired and (paired["obs_id"] != obs or paired["result"] != "matched"):
                paired = None
            for clock in clocks:
                identity = source, clock, external
                if (source, clock) not in sound:
                    continue
                if identity in ids:
                    raise ValueError("duplicate portal ID on a reconciled scan")
                ids.add(identity)
                tally = scans[source, clock]
                tally["commercial"] += 1
                tally["floor"] += floor is not None
                tally["known_vat"] += vat in BINARY
                tally["street"] += clue is not None
                tally["shop_clue_subset"] += source == "imot" and kind == "Shop" and clue is not None
                tally["still_current"] += present
                if not paired:
                    continue
                tally["comparison_subset"] += 1
                for field, value in (("floor", floor), ("vat", vat if vat in VAT else None)):
                    ref = paired["ref"].get(field)
                    extra = paired[field]
                    if ref is not None:
                        tally[field + "_labels"] += 1
                    for stage in ("saved", "plus_panel"):
                        candidate = value
                        if stage == "plus_panel" and value is None and extra["status"] == "structured":
                            candidate = extra["value"]
                        if candidate is not None:
                            suffix = "unsupported" if ref is None else "exact" if candidate == ref else "wrong"
                            tally[field + "_" + stage + "_" + suffix] += 1
    expected = {(s, t) for s, t in sound if s in ("imot", "imot_sale")}
    if scans.keys() != expected:
        raise ValueError("missing replay for reconciled Imot scan")
    # Keep rows per scan. Pooling them as independent trials would give
    # undue weight to long-lived listings with the same observation.
    return [{"source": s, "observed": t, **scans[s, t]} for s, t in sorted(scans)]
