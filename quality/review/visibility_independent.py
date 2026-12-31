"""Independent 45-case follow-up. All inputs are invented locally.

From a backend checkout, run with the scraper environment and Python -B.
Pass --revision d2d8a7a for the earlier reader, or omit it for current code.
When imported by the paired runner, evaluate() uses that runner's reader.
The cases deliberately overlap earlier findings and are not additive samples.
"""
import argparse
from collections import Counter
import json
from pathlib import Path
import subprocess
import sys
import types


CLAIM = "Сграда с идентификатор 68134.999999.99999.999."


def script(body):
    payload = body if isinstance(body, str) else json.dumps(body)
    return f'<script type="application/ld+json">{payload}</script>'


def metadata(offer, variant):
    """One local JSON-LD script, or a controlled combination of scripts."""
    raw = json.dumps(offer)
    first = script(raw)
    if variant == "valid":
        return first
    if variant == "duplicate_key":
        return script(raw.replace('"sku":', '"sku":"wrong","sku":'))
    if variant == "second_duplicate":
        return first + script(raw.replace('"price":', '"availability":"SoldOut","availability":"InStock","price":'))
    if variant == "opposite_action":
        copy = dict(offer, businessFunction="http://purl.org/goodrelations/v1#LeaseOut")
        del copy["url"]
        return first + script(copy)
    if variant == "template":
        return "<template>" + first + "</template>"
    if variant == "sold":
        return script(dict(offer, availability="https://schema.org/SoldOut"))
    if variant == "twice":
        return first + first
    if variant == "other_offer":
        return first + script({"@type": "Offer", "url": "https://example.test/other",
                               "businessFunction": "http://purl.org/goodrelations/v1#LeaseOut"})
    if variant == "future":
        return script(dict(offer, validFrom="2999-01-01"))
    raise ValueError("unexpected test variant")


def page(*, sale=True, description=CLAIM, variant="valid", extra="", level="2"):
    serial = ("1" if sale else "2") + "m" + "5" * 15
    title = "Продава МАГАЗИН" if sale else "Дава под Наем МАГАЗИН"
    action = "prodava" if sale else "dava-pod-naem"
    url = f"https://www.imot.bg/obiava-{serial}-{action}-magazin-grad-sofiya-tsentar-ul-testova"
    offer = {
        "@type": "Offer", "url": url, "price": "1100", "priceCurrency": "EUR",
        "itemOffered": {"@type": "Product", "sku": serial, "url": url,
                        "address": {"streetAddress": "ул. Грешна №3"}},
        "seller": {"@type": "Organization", "address": {"streetAddress": "ул. Тайна №42"}},
    }
    # Keep the original synthetic panel's order, including two distracting
    # address labels. Neither is evidence for the advertised property.
    body = f"""<link rel="canonical" href="{url}">
    <div class="obTitle"><h1>{title}<span>Обява: {serial}</span>{extra}</h1></div>
    <div class="advHeader"><div class="location">град София, Център<div>ул. Тестова</div></div></div>
    <div class="adParams"><div>Площ: <strong>52,50 m<sup>2</sup></strong></div><div>Етаж: <strong>{level}</strong></div></div>
    <div class="adPrice"><div class="price"><div class="cena">1 100 €</div><div>Цената е с ДДС</div></div></div>
    <div class="moreInfo"><div class="text">{description}</div></div>
    <div class="dealer">Етаж: 12. Адрес на магазина: ул. Грешна №21. Цената е с ДДС.</div>
    {metadata(offer, variant)}"""
    return url, body


def cases():
    for style, allow in (
        ("display:none ! important", False), ("display:none/**/", False),
        ("display:/**/none", False), ("content-visibility:hidden", False),
        ("visibility:hidden ! important", False), ("opacity:-0.0", False),
        ("opacity:0.1", True), ("display:inline ! important", True),
    ):
        yield "style", allow, {"level": f'<span style="{style}">2</span>'}
    for variant in ("valid", "duplicate_key", "second_duplicate", "opposite_action",
                    "template", "sold", "twice", "other_offer", "future"):
        yield "json", variant in ("valid", "other_offer"), {"variant": variant}
    for extra in (
        " ПРОДАДЕН!", "<div>Дава под наем МАГАЗИН</div>",
        '<div class="status">Продадено!</div>', "<strong>Тази оферта е неактивна.</strong>",
        "<span hidden>test</span>", "",
    ):
        yield "title", not extra, {"extra": extra}
    for text, sale, allow in (
        ("Обявата е деактивирана.", False, False), ("Тази обява е изтекла.", True, False),
        ("Статус: продадено.", True, False), ("Отдаден!", False, False), ("Отдаден!", True, True),
        ("Помещението е наето.", True, True), ("Съседният магазин е продаден.", True, True),
        ("Обявата е спряна.", False, False), ("Офертата е закрита.", True, False),
        ("Имотът е нает.", False, False),
    ):
        yield "status", allow, {"sale": sale, "description": text + "\n" + CLAIM}
    for text, target in (
        ("Магазинът е на партер.", "floor"), ("Цената е без ДДС.", "vat"),
        ("Адрес на магазина: ул. Втора №8", "road"), ("Имотът е продаден!", "state"),
    ):
        for fragment in ("", " <i hidden>icon</i>", ' <span class="dealer">other</span>'):
            yield "mixed_" + target, False, {"description": text + fragment}


def evaluate():
    from gallery import photos

    tally = Counter()
    for family, allow, inputs in cases():
        url, body = page(**inputs)
        evidence = photos("imot", url, body, locations=True)["location"]
        category = evidence["category"]
        detail = evidence.get("commercial") or {}
        if family in ("style", "mixed_floor", "mixed_vat"):
            name = "vat" if family == "mixed_vat" else "floor"
            positive = detail.get(name, {}).get("value") is not None
        elif family == "mixed_road":
            positive = category in ("address", "building") or "street_label" in detail
        elif allow:
            positive = bool(detail) and category == "building"
        else:
            positive = bool(detail) or category not in ("unavailable", "conflict")
        mark = ("TP" if positive else "FN") if allow else ("FP" if positive else "TN")
        tally[family + "_" + mark] += 1
    if sum(tally.values()) != 45:
        raise ValueError("unexpected control count")
    return dict(sorted(tally.items()))


def install_reader(root, revision):
    """Load exact tracked modules into memory without writing the checkout."""
    sys.path.insert(0, str(root / "scraper"))
    if revision == "work":
        return
    for name in ("listing_fields", "commercial_detail", "location_evidence", "gallery"):
        path = f"scraper/{name}.py"
        code = subprocess.check_output(["git", "show", f"{revision}:{path}"], cwd=root)
        module = types.ModuleType(name)
        module.__file__ = str(root / path)
        sys.modules[name] = module
        exec(compile(code, module.__file__, "exec"), vars(module))


def offline(event, args):
    if event.startswith("socket."):
        raise RuntimeError("no network in synthetic checks")


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--root", type=Path, default=Path.cwd(), help="Backend checkout")
    cli.add_argument("--revision", choices=("work", "924665b", "d2d8a7a", "b70cf05"), default="work")
    args = cli.parse_args()
    sys.addaudithook(offline)
    install_reader(args.root.resolve(), args.revision)
    detail = evaluate()
    totals = Counter()
    for label, count in detail.items():
        totals[label.rsplit("_", 1)[1]] += count
    print(json.dumps({"revision": args.revision, "totals": totals, "cases": detail}, sort_keys=True))

