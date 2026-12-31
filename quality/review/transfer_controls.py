"""Transfer controls for leased sales, billing and multiple styling classes."""

from collections import Counter
from review.availability_controls import probe
from review.terms_controls import swap


def sale(**options):
    return probe(sale=True, **options)


def evaluate():
    report = Counter()
    for name, want, check, kwargs in [
        ("plain-sale", True, sale, {}),
        (
            "leased-sale",
            True,
            sale,
            dict(
                description="Магазинът е отдаден под наем. Продава се с дългосрочен наемател."
            ),
        ),
        (
            "leased-investment",
            True,
            sale,
            dict(description="Имотът е отдаден под наем и се продава като инвестиция."),
        ),
        (
            "leased-rental",
            False,
            probe,
            dict(description="Магазинът е отдаден под наем."),
        ),
        ("sold-sale", False, sale, dict(description="Магазинът е продаден.")),
        ("sold-withdrawn", False, sale, dict(description="Обявата е свалена.")),
        ("rate-vat-day", False, probe, dict(vat="Цената е с ДДС на ден")),
        ("rate-vat-week", False, probe, dict(vat="Цената е с ДДС за седмица")),
        ("rate-vat-sqm", False, probe, dict(vat="Цената е с ДДС за кв.м.")),
        ("rate-vat-monthly-sale", False, sale, dict(vat="Цената е с ДДС на месец")),
        (
            "monthly-paid",
            True,
            probe,
            dict(vat="Цената е с ДДС", price_note="<span>на месец</span>"),
        ),
        ("monthly-sale", False, sale, dict(price_note="<span>на месец</span>")),
        (
            "daily-split",
            False,
            probe,
            dict(price_note="<span>на</span><span>ден</span>"),
        ),
        (
            "monthly-split",
            True,
            probe,
            dict(price_note="<span>на</span><span>месец</span>"),
        ),
        (
            "vat-sticky-multiclass",
            False,
            probe,
            swap(
                '<div class="obTitle">',
                '<div class="PriceInfo text">Цената е без ДДС</div><div class="obTitle">',
            ),
        ),
        (
            "vat-sticky-same",
            True,
            probe,
            swap(
                '<div class="obTitle">',
                '<div class="PriceInfo text">Цената е с ДДС</div><div class="obTitle">',
            ),
        ),
    ]:
        detail, _ = check(**kwargs)
        got = bool(
            detail and (not name.startswith("vat-sticky") or "value" in detail["vat"])
        )
        report["TP" if got and want else "FP" if got else "FN" if want else "TN"] += 1
    return dict(report)
