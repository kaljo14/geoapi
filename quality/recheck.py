"""Optional, serial Imot field check. Network disabled unless explicitly requested.

No HTML, contacts, free text, map data, images or seller fields in the private
ledger. Rechecking a page is a new observation, never a historical backfill.
"""
import argparse
from contextlib import contextmanager
from datetime import datetime, timezone
from decimal import Decimal
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile

from bs4 import BeautifulSoup
import httpx
from lxml import etree

from cohorts import assignment, date_streets, final_validation, follow_up, identity_audit, key, read, validation
from controls import AVAILABILITY_FREEZE, BINDING_FREEZE, TERMS_FREEZE, BUILDING_FREEZE, SERVICE_FREEZE, DATES_FREEZE
from cues import mentions, screen

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "scraper"))
from commercial_detail import commercial_detail, identity, property_text
from gallery import AGENT, PORTALS, Reader, photos


def reference(body, *, numbered=False):
    """Second DOM engine + visible labels, independent of production parsing."""
    soup = BeautifulSoup(body, "html.parser")
    result = {}
    panels = soup.select(".adParams")
    if len(panels) == 1:
        labels = [tag.get_text(" ", strip=True) for tag in panels[0].select(":scope > div")]
        entries = [s.split(":", 1)[1].strip().lower() for s in labels if s.startswith("Етаж:")]
        if len(entries) == 1:
            raw = entries[0]
            if re.fullmatch(r"[а-я0-9 .-]{1,28}", raw) and not re.search(r"\d{4}", raw):
                result["floor_label"] = raw
            v = raw.partition(" от ")[0]
            if v in ("партер", "сутерен", "мазе"):
                result["floor"] = 0 if v == "партер" else -1
            elif re.fullmatch(r"-?\d{1,2}(?:-(?:ви|ри|ти|ми|и))?", v):
                result["floor"] = int(re.match(r"-?\d+", v)[0])
        labels = [s.replace("ТEЦ:", "ТЕЦ:", 1) if s.startswith("ТEЦ:") else s for s in labels]
        seen = {"Строителство": "construction", "Година на строителство": "year",
                "ТЕЦ": "tec", "Газ": "gas", "Особености": "features", "Етаж": "floor",
                "Площ": "area", "Състояние": "condition", "Отопление": "heating"}
        result["visible"] = [seen.get(s.partition(":")[0].strip(), "other") for s in labels]
        attrs = {}
        if result.get("floor") is not None:
            _, _, number = result["floor_label"].partition(" от ")
            if number.isascii() and number.isdigit() and 0 < int(number) <= 99:
                attrs["storeys"] = int(number)
        for field in ("Строителство", "ТЕЦ", "Газ", "Година на строителство"):
            values = [s.partition(":")[2].strip().lower() for s in labels if s.startswith(field + ":")]
            if len(values) != 1:
                continue
            value = values[0]
            if field == "Газ" and value in ("да", "не"):
                attrs["gas"] = value == "да"
            if field == "ТЕЦ":
                tag = {"да": "yes", "не": "no", "лок.отопл.": "local"}.get(value.replace(" ", ""))
                if tag:
                    attrs["tec"] = tag
            if field == "Година на строителство":
                digits = value.removesuffix(" г.").removesuffix(" г")
                if digits.isdigit() and len(digits) == 4 and 1800 <= int(digits) <= datetime.now(timezone.utc).year:
                    attrs["year"] = int(digits)
            if field == "Строителство":
                material, _, tail = value.partition(",")
                choice = {"тухла": "brick", "панел": "panel", "епк": "epk", "пк": "pk",
                          "гредоред": "timber", "метална конструкция": "metal"}.get(material.strip())
                parts = tail.strip().split()
                if (len(parts) == 2 and parts[1] in ("г.", "г") and re.fullmatch(r"[12][0-9]{3}", parts[0])
                        and 1800 <= int(parts[0]) <= datetime.now(timezone.utc).year):
                    attrs["year"] = int(parts[0])
                if tail.strip().startswith("въведен в експлоатация ") and tail.endswith((" г.", " г")):
                    times = re.findall(r"\b[12][0-9]{3}\b", tail)
                    if len(times) in (1, 2):
                        attrs["commissioning"] = [int(times[0]), int(times[-1])]
                if choice:
                    attrs["construction"] = choice
                elif value:
                    result["visible"].append("other_construction_format")
        result["attributes"] = attrs
    # The separate sticky panel repeats VAT, not the primary price node.
    notes = [n.get_text(" ", strip=True).lower() for n in soup.select(".contactsBox .PriceInfo")]
    if len(notes) == 1:
        result["vat"] = {"цената е с ддс": "included", "цената е без ддс": "excluded",
                         "цената е с включено ддс": "included",
                         "не се начислява ддс": "not_charged"}.get(notes[0])
        result["vat_label"] = result["vat"] or ("other" if notes[0] else "blank")
    location = soup.select(".advHeader .location > div")
    if len(location) == 1:
        raw = " ".join(location[0].stripped_strings).strip().lower()
        # Save only a street-level label. Never record a house number.
        if (re.fullmatch(r'(?:бул|ул|пл)\.\s*[а-яa-z .„“”"\-]{2,65}', raw)
                or (numbered and re.fullmatch(r'ул\.\s*[„“"]?[1-9][0-9]{0,2}[“”"]?', raw))
                or re.fullmatch(r'ул\.\s*[„“"]?[0-9]{1,2}-(?:ти|ми|ви|ри) (?:август|септември|декември)[“”"]?', raw)):
            result["street"] = raw
        else:
            result["other_location"] = True
    content = soup.select(".moreInfo > .text")
    if len(content) == 1:
        text = content[0].get_text(" ", strip=True).lower()
        result["floor_mention"] = bool(re.search(r"партер|етаж|сутерен|\bет\.", text))
        result["vat_mention"] = "ддс" in text
        result["id_mention"] = bool(re.search(r"68134(?:\.\d+){3,4}\b", text))
        result["address_marker"] = bool(re.search(r"\b(?:ул|бул|пл)\..{2,55}№\s*\d", text))
        result["mentions"] = mentions(text)
    return result


def compare(body, row, *, numbered=False, gallery=photos, detail=commercial_detail, ref=None):
    doc = etree.HTML(body.encode(), parser=etree.HTMLParser(encoding="utf-8", no_network=True))
    if doc is None or doc.xpath("//*[@id='challenge-form' or @id='cf-challenge-running']") or re.match(
            r"just a moment|access denied|captcha|attention required", doc.xpath("normalize-space(//title)"), re.I):
        raise ValueError("unexpected page or challenge")
    if len(doc.xpath('//div[@class="obTitle"]/h1')) != 1:
        return {"result": "unavailable"}
    if doc.xpath('//link[@rel="canonical"]/@href') != [row["url"]]:
        return {"result": "different_url"}
    if ref is None:
        ref = reference(body, numbered=numbered)
    geo = gallery("imot", row["url"], body, locations=True)["location"]
    data = geo.get("commercial")
    result = {"ref": ref, "page_location": geo["category"], "page_generic": geo.get("generic", False)}
    if not data:
        return dict(result, result="unbound")
    if data["kind"] != row["raw_kind"] or data["district"] != row["district"]:
        return dict(result, result="different_type_or_district")
    if not row["area"] or Decimal(data["area"]) != Decimal(row["area"]):
        return dict(result, result="different_area")
    period = "month" if row["source"] == "imot" else "total"
    if (not row["price"] or row["currency"] != "EUR" or Decimal(data["price"]) != Decimal(row["price"])
            or row["price_from"] or row["max_area"] or row["transaction"] != row["market"] or row["period"] != period):
        return dict(result, result="different_terms")
    panel = detail(doc, row["url"], include_text=False)
    if not panel:
        raise ValueError("primary panel missing")
    if data.get("street_label"):
        result["header"] = data["street_label"].casefold()
    if data.get("attributes"):
        result["attributes"] = data["attributes"]
    return dict(result, result="matched", floor=data["floor"], vat=data["vat"], rule=data["rule"],
                panel={f: panel[f] for f in ("floor", "vat")},
                cues=screen(property_text(doc), market=row["market"], area=row["area"]))


def needs_review(record):
    ref = record.get("ref", {})
    return (record["result"] == "matched" and (
        record["group"] == "location_review" or ref.get("vat_label") == "other"
        or ref.get("floor_mention") or ref.get("vat_mention")))


@contextmanager
def frozen_readers(commits=(AVAILABILITY_FREEZE, TERMS_FREEZE)):
    """Load exact committed readers. Never run old network code or persist HTML."""
    root = Path(__file__).resolve().parents[1]
    names = ("commercial_detail", "listing_fields", "location_evidence", "gallery")
    current = {name: sys.modules[name] for name in names}
    readers = {}
    try:
        with tempfile.TemporaryDirectory() as old:
            for commit in commits:
                folder = Path(old) / commit
                folder.mkdir()
                for name in names:
                    data = subprocess.check_output(["git", "show", f"{commit}:scraper/{name}.py"], cwd=root)
                    (folder / f"{name}.py").write_bytes(data)
                    sys.modules.pop(name, None)
                sys.path.insert(0, str(folder))
                try:
                    import gallery as previous
                    readers[commit[:7]] = (previous.photos, previous.commercial_detail)
                finally:
                    sys.path.remove(str(folder))
            sys.modules.update(current)
            yield readers
    finally:
        sys.modules.update(current)


def paired(body, row, readers):
    result = compare(body, row)
    if result["result"] in ("different_url", "unavailable"):
        return result
    for name, (gallery, detail) in readers.items():
        old = compare(body, row, gallery=gallery, detail=detail, ref=result.get("ref"))
        result.setdefault("frozen", {})[name] = {k: v for k, v in old.items() if k != "ref"}
    return result


def run(rows, ledger, limit, *, resume=False, revisit=None, dates=False, validation_cards=None, follow=None, audit=None,
        final=None, readers=None, archive=None, buildings=None, new_sales=None, materials=None):
    if ledger.resolve().is_relative_to(Path(__file__).resolve().parents[1]) or ledger.is_symlink():
        raise ValueError("choose a private ledger outside the repository")
    panels = date_streets(rows) if dates else assignment(rows)
    if validation_cards:
        panels = validation(rows, read(validation_cards))
    if follow:
        panels = follow_up(rows, follow)
    if audit:
        panels = identity_audit(rows, audit)
    if final:
        panels = final_validation(rows, final)
    if archive:
        from archives import release, selection
        panels = selection(release(archive[0])[0], rows, archive[1])
    if buildings:
        from attributes import building_checks
        panels = building_checks(rows, buildings)
    if new_sales:
        import attributes
        panels = attributes.new_sales(rows, new_sales)
    if materials:
        from attributes import material_checks
        panels = material_checks(rows, materials)
    selected = [(name, r) for name, items in panels.items() for r in items]
    if revisit:
        first = {key(r): r for r in read(revisit)}
        if {k: v["obs_id"] for k, v in first.items()} != {key(r): r["obs_id"] for _, r in selected}:
            raise ValueError("first pass does not cover this snapshot")
        selected = [(g, r) for g, r in selected if needs_review(first[key(r)])]
    if len(selected) != len({key(r) for _, r in selected}):
        raise ValueError("overlapping groups")
    prior = {key(r): r["obs_id"] for r in read(ledger)} if resume else {}
    if not prior.items() <= {key(r): r["obs_id"] for _, r in selected}.items():
        raise ValueError("different snapshot")
    root, encoding = PORTALS["imot"]
    os.umask(0o077)
    with ledger.open("a" if resume else "x", encoding="utf-8") as out, httpx.Client(
            headers={"User-Agent": AGENT, "Accept-Language": "bg"}, timeout=15, trust_env=False,
            follow_redirects=False) as client:
        reader = Reader(client, root=root, encoding=encoding)
        reader.delays = ()  # No retries or parallel requests, stop on throttling.
        for n, (group, r) in enumerate(selected[:limit], 1):
            if key(r) in prior:
                continue
            link = identity(r["url"])
            op = {"imot": "2", "imot_sale": "1"}[r["source"]]
            if not link or link[0][2:] != r["id"] or link[0][0] != op:
                raise ValueError("bad identity in sample")
            try:
                body = reader.fetch(r["url"])
                result = (paired(body, r, readers) if readers else compare(
                    body, r, numbered=group in ("numbered_streets", "follow_up", "identity_audit")))
            except ValueError as exc:
                if str(exc) not in ("HTTP 404", "HTTP 410", "HTTP 301", "HTTP 302"):
                    raise
                result = {"result": "unavailable"}
            record = dict(result, group=group, checked_at=datetime.now(timezone.utc).isoformat(),
                          source=r["source"], id=r["id"], obs_id=r["obs_id"])
            print(json.dumps(record, ensure_ascii=False), file=out, flush=True)
            print(n, group, record["result"], flush=True)


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("snapshot", type=Path)
    cli.add_argument("ledger", type=Path)
    cli.add_argument("--resume", action="store_true")
    mode = cli.add_mutually_exclusive_group()
    mode.add_argument("--revisit", type=Path, help="first-pass ledger, recheck only relevant cases")
    mode.add_argument("--date-streets", action="store_true", help="separate audit of URL date names")
    mode.add_argument("--validation-cards", type=Path, help="holdout, excluding cards from this previous ledger")
    mode.add_argument("--follow-up", type=Path, help="private ledger directory, targeted post-freeze quality checks")
    mode.add_argument("--identity-audit", type=Path, help="private ledgers for small availability/identity regression")
    mode.add_argument("--final-validation", type=Path, help="private ledgers to exclude from fresh final checks")
    mode.add_argument("--archive-validation", type=Path, nargs=2, metavar=("RELEASE", "LEDGERS"),
                      help="unseen Imot shops with stable terms in the historical research release")
    mode.add_argument("--building-validation", type=Path, help="bounded comparison of structured formats")
    mode.add_argument("--new-sales", type=Path, help="20 previously unvisited sales to compare construction labels")
    mode.add_argument("--materials", type=Path, help="previously unparsed construction labels only")
    mode.add_argument("--layout", type=Path, help="repeat the fixed 40-ad paired validation with the binding guards")
    cli.add_argument("--live", action="store_true", required=True, help="only after confirming permission")
    cli.add_argument("--limit", type=int, default=10)
    args = cli.parse_args()
    if not 1 <= args.limit <= 300:
        cli.error("limit must be 1..300")
    if args.layout:
        with frozen_readers((BINDING_FREEZE,)) as readers:
            run(read(args.snapshot), args.ledger, min(args.limit, 40), resume=args.resume, final=args.layout,
                readers=readers)
    elif args.materials:
        with frozen_readers((DATES_FREEZE,)) as readers:
            run(read(args.snapshot), args.ledger, args.limit, resume=args.resume, materials=args.materials,
                readers=readers)
    elif args.new_sales:
        with frozen_readers((SERVICE_FREEZE,)) as readers:
            run(read(args.snapshot), args.ledger, args.limit, resume=args.resume, new_sales=args.new_sales,
                readers=readers)
    elif args.building_validation:
        with frozen_readers((BUILDING_FREEZE,)) as readers:
            run(read(args.snapshot), args.ledger, args.limit, resume=args.resume, buildings=args.building_validation,
                readers=readers)
    elif args.final_validation:
        with frozen_readers() as readers:
            run(read(args.snapshot), args.ledger, args.limit, resume=args.resume, final=args.final_validation,
                readers=readers)
    else:
        run(read(args.snapshot), args.ledger, args.limit, resume=args.resume, revisit=args.revisit,
            dates=args.date_streets, validation_cards=args.validation_cards, follow=args.follow_up,
            audit=args.identity_audit, archive=args.archive_validation)
