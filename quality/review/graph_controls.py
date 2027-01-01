"""Synthetic conflicts in alternative JSON-LD structures and explicit status labels."""
from collections import Counter
import json

from review.availability_controls import probe


def checks():
    serial = "2m" + "7" * 15
    url = f"https://www.imot.bg/obiava-{serial}-dava-pod-naem-magazin-grad-sofiya-tsentar-ul-primerna"
    sold = {"@type": "Offer", "url": url, "availability": "https://schema.org/SoldOut",
            "itemOffered": {"@type": "Product", "sku": serial}}
    other = {"@type": "Offer", "url": "https://example.test/other", "availability": "SoldOut",
             "itemOffered": {"@type": "Product", "sku": "OTHER"}}
    product = {"@type": "Product", "sku": serial}
    for kind in (["Offer"], ["Offer", "Thing"], "https://schema.org/Offer", "http://schema.org/Offer",
                 "schema:Offer", "AggregateOffer", "https://schema.org/AggregateOffer"):
        yield "type", False, sold | {"@type": kind}
        yield "type", True, other | {"@type": kind}
    for outer in (
        sold, [sold], {"@graph": [sold]}, {"@graph": sold},
        {"mainEntity": sold}, {"mainEntity": {"offers": [sold]}},
        product | {"offers": sold}, product | {"offers": [sold]},
        product | {"offers": {"@type": "Offer", "availability": "SoldOut"}},
        product | {"offers": {"availability": "SoldOut"}},
        {"@type": "Product", "url": url, "offers": [{"availability": "SoldOut"}]},
        {"@type": "Product", "url": url, "offers": {"@id": url, "availability": "SoldOut"}},
        {"@type": "ItemList", "itemListElement": [{"item": sold}]},
        {"@type": "Offer", "url": "https://example.test/other", "sku": serial, "availability": "SoldOut"},
        {"@type": "Offer", "url": "https://example.test/other", "itemOffered": {"url": url}},
    ):
        yield "structure", False, outer
    for outer in (
        other, [other], {"@graph": [other]}, {"@graph": other}, {"mainEntity": other},
        {"@type": "Product", "sku": "OTHER", "offers": other},
        {"@type": "Organization", "name": "Example"},
        {"@context": "https://schema.org", "@type": "WebSite", "url": url},
    ):
        yield "structure", True, outer
    for text, active in (
        ("Обявата е изтрита.", False), ("Офертата е отменена.", False),
        ("Обявата не е валидна.", False), ("Статус - продадена", False),
        ("Статус на имота – резервиран!", False), ("Статус — продадено.", False),
        ("Офертата е временно спряна.", False), ("Тази оферта вече не е валидна.", False),
        ("Обявата е валидна.", True), ("Офертата не е отменена.", True),
        ("Статус - свободна", True),
        ("Статус на имота – отдаден под наем.", True),
    ):
        yield "status", active, text
    yield "meeting", True, "Отменена е предишната среща."


def evaluate():
    tally = Counter()
    claim = "Сграда с идентификатор 68134.999999.99999.999."
    for family, expected, arg in checks():
        if family in ("status", "meeting"):
            facts, category = probe(sale=True, description=arg + "\n" + claim)
        else:
            extra = '<script type="application/ld+json">' + json.dumps(arg) + "</script>"
            facts, category = probe(sale=True, description=claim, replacements=[("</script>", "</script>" + extra)])
        if family == "meeting" and (not facts or category not in ("building", "conflict")):
            outcome = "wrong"
        elif expected:
            outcome = "TP" if facts and category == "building" else "FN"
        else:
            outcome = "FP" if facts or category not in ("unavailable", "conflict") else "TN"
        tally[family + "_" + outcome] += 1
    return dict(sorted(tally.items()))
