"""Fresh synthetic controls for stale listings, mixed evidence and optional street labels."""

import json
from collections import Counter
from address import road_slug as slug
import gallery


def probe(
    *,
    street="ул. Примерна",
    description="",
    suffix="",
    offer_extra=None,
    title_street=None,
    price_note="",
    vat="Цената е с ДДС",
    floor="Партер",
    duplicate=False,
    hidden_title=False,
    district="Център",
    url_suffix=None,
    replacements=(),
    sale=False,
):
    serial = "2m" + "7" * 15
    url = (
        "https://www.imot.bg/obiava-"
        + serial
        + "-dava-pod-naem-magazin-grad-sofiya-tsentar"
    )
    if url_suffix is None:
        url_suffix = ("-" + slug(street).replace(" ", "-")) if street else ""
    url += url_suffix
    offer = {
        "@type": "Offer",
        "url": url,
        "priceCurrency": "EUR",
        "price": "700",
        "itemOffered": {"sku": serial, "@type": "Product", "url": url},
    }
    offer.update(offer_extra or {})
    field = f"<div>{street}</div>" if street else ""
    if duplicate:
        field = field * 2
    title_extra = f"<div>{title_street}</div>" if title_street else ""
    heading_attr = "hidden" if hidden_title else ""
    body = f'''<html><head><link rel="canonical" href="{url}">
        <script type="application/ld+json">{json.dumps(offer)}</script></head><body>
        <div class="ad2023"><div class="left">
        <div class="advHeader"><div class="location">град София, {district}{field}{suffix}</div></div>
        <div class="adPrice"><div class="price"><div class="cena">700 €</div>{price_note}<div>{vat}</div></div></div>
        <div class="adParams"><div>Площ:<strong>100 m²</strong></div><div>Етаж:<strong>{floor}</strong></div></div>
        <div class="moreInfo"><div class="text">{description}</div></div></div>
        <div class="right"><div class="sticky"><div class="contactsBox">
        <div class="obTitle"><h1 {heading_attr}>Дава под наем МАГАЗИН<div>град София, {district}</div>{title_extra}<span>Обява: {serial}</span></h1></div>
        </div></div></div></div></body></html>'''
    for before, after in replacements:
        if before not in body:
            raise ValueError("fixture replacement did not match")
        body = body.replace(before, after, 1)
    if sale:
        url = url.replace(serial, "1" + serial[1:]).replace("dava-pod-naem", "prodava")
        body = (body.replace(serial, "1" + serial[1:]).replace("dava-pod-naem", "prodava")
                .replace("Дава под наем", "Продава"))
    record = gallery.photos("imot", url, body, locations=True)["location"]
    return record.get("commercial"), record["category"]


def evaluate():
    report = Counter()

    def check(method, name, want, **kw):
        facts, category = probe(**kw)
        got = bool(facts and ("street_label" in facts if method == "street" else True))
        mark = "TP" if got and want else "FP" if got else "TN" if not want else "FN"
        report[method, mark] += 1

    for name, want, kwargs in [
        ("plain", True, {}),
        ("number", True, {"street": "ул. 325"}),
        ("dated", True, {"street": "ул. 8-ми декември"}),
        ("roman", True, {"street": "бул. Цар Борис III"}),
        ("no-location", False, {"street": ""}),
        ("bad-location", False, {"street": "ул. Примерна №7"}),
        ("range", False, {"street": "ул. 225-1"}),
        ("multiple", False, {"duplicate": True}),
        ("relational", False, {"street": "ул. до Примерна"}),
        ("contact", False, {"street": "ул. Контакти"}),
        ("placeholder", False, {"street": "ул. Няма информация"}),
        ("placeholder-request", False, {"street": "ул. При запитване"}),
        ("placeholder-owner", False, {"street": "ул. По договаряне"}),
        ("wrong-title", False, {"title_street": "ул. Втора"}),
        (
            "prose-conflict",
            False,
            {"description": "Адрес на магазина: ул. „Втора“ №13"},
        ),
        ("competing-street", False, {"description": "Адрес на магазина: ул. „Втора“"}),
        ("hidden-title", False, {"hidden_title": True}),
        ("after-field", False, {"suffix": " и съседен офис"}),
        ("unbound", False, {"url_suffix": "-ul-vtora"}),
    ]:
        check("street", name, want, **kwargs)
    for name, want, kwargs in [
        ("monthly", True, {"price_note": "<span>на месец</span>"}),
        ("secondary-rate", True, {"price_note": "<span>(7 €/м²)</span>"}),
        ("daily", False, {"price_note": "<span>/ден</span>"}),
        ("nightly", False, {"price_note": "<span>на нощувка</span>"}),
        ("daily-adverb", False, {"price_note": "<span>дневно</span>"}),
        ("weekly-adverb", False, {"price_note": "<span>седмично</span>"}),
        ("annual-adverb", False, {"price_note": "<span>годишно</span>"}),
        (
            "ld-price",
            False,
            {"offer_extra": {"priceSpecification": {"unitCode": "DAY", "price": 700}}},
        ),
        (
            "ld-current",
            True,
            {"offer_extra": {"availability": "https://schema.org/InStock"}},
        ),
        (
            "ld-sold",
            False,
            {"offer_extra": {"availability": "https://schema.org/SoldOut"}},
        ),
        (
            "ld-deleted",
            False,
            {"offer_extra": {"availability": "https://schema.org/Discontinued"}},
        ),
        ("ld-expired", False, {"offer_extra": {"priceValidUntil": "2000-01-01"}}),
        (
            "ld-no-longer-available",
            False,
            {"offer_extra": {"availability": "OutOfStock"}},
        ),
    ]:
        check("identity", name, want, **kwargs)
    return {f"{k[0]}_{k[1]}": v for k, v in sorted(report.items())}
