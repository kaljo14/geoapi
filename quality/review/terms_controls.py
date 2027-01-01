"""Fresh targeted failure models. The denominator is a stress suite only."""

from collections import Counter
import datetime
from review.availability_controls import probe


def swap(a, b):
    return {"replacements": [(a, b)]}


def extra(value):
    old = '<div class="obTitle">'
    return swap(old, f'<div class="PriceInfo">{value}</div>' + old)


PARAM = "<div>Етаж:<strong>Партер</strong></div>"


def without(text):
    return dict(description=text, **swap(PARAM, ""))


def without_vat(text):
    return dict(description=text, vat="")


def challenges():
    # term freshness, per-period mismatches and vendor-declared withdrawal
    today = datetime.datetime.now(datetime.timezone.utc)
    for name, want, other in (
        (
            "future",
            False,
            {"validFrom": (today + datetime.timedelta(days=9)).isoformat()},
        ),
        ("past", True, {"validFrom": (today - datetime.timedelta(days=9)).isoformat()}),
        (
            "closing",
            False,
            {"validThrough": (today + datetime.timedelta(days=3)).isoformat()},
        ),
        (
            "later",
            True,
            {"validThrough": (today + datetime.timedelta(days=10)).isoformat()},
        ),
        ("bad-deadline", False, {"availabilityEnds": "invalid"}),
        ("price-qty", False, {"unitText": "hour"}),
        ("json-billing", False, {"billingDuration": 1}),
        (
            "availability-hidden",
            False,
            {"availability": "https://schema.org/OutOfStock"},
        ),
        ("limited-open", True, {"availability": "LimitedAvailability"}),
    ):
        yield "identity", name, want, dict(offer_extra=other)
    for name, want, rate in (
        ("per-hour", False, "/час"),
        ("per-24h", False, "за 24 часа"),
        ("per-day", False, "на ден"),
        ("per-night", False, "за нощувка"),
        ("per-month", True, "на месец"),
        ("per-sqm", False, "за кв.м"),
        ("per-week", False, "/седмица"),
        ("per-quarter", False, "за тримесечие"),
        ("per-six", False, "за 6 месеца"),
        ("per-season", False, "за сезон"),
        ("abbrev-month", True, "/мес."),
        ("seasonal-en", False, "/season"),
        ("per-year", False, "/год."),
        ("per-hour-abbr", False, "/ч."),
        ("per-square-cyr", False, "/кв.м."),
        ("per-foreign", False, "/week"),
    ):
        yield "identity", name, want, dict(price_note="<small>" + rate + "</small>")
    for tag, text in (
        ("withdrawn", "Обявата е свалена."),
        ("gone", "Офертата вече не е актуална."),
        ("leased", "Магазинът вече е отдаден под наем."),
        ("obsolete", "Обявата не е актуална. Моля не звънете."),
        ("forbidden", "Обектът не се отдава под наем."),
    ):
        yield "identity", tag, False, dict(description=text)
    # sticky price information can visibly contradict the primary panel
    for name, want, info in (
        ("same", True, "Цената е с ДДС"),
        ("different", False, "Цената е без ДДС"),
        ("not-charged", False, "Не се начислява ДДС"),
        ("unrelated", True, "Персонална оферта"),
    ):
        yield "vat", name, want, extra(info)
    for name, text, want in (
        ("actual", "Цената е с ДДС.", True),
        ("different", "Цената е без ДДС.", False),
        ("not-charged", "Върху цената не се начислява ДДС.", False),
        ("not-charged-direct", "За имота не се начислява ДДС.", False),
        ("old-charge", "Преди три години цената е била без ДДС.", True),
    ):
        yield "vat", name, want, dict(description=text)
    for name, text, want in (
        ("ground", "Магазинът е на партер.", True),
        ("fragment", "Магазинът е на партер. И на втори етаж.", False),
        (
            "conditional",
            "Магазинът е на партер. При сключване на договор за второ помещение.",
            False,
        ),
        ("separate-ad", "Отдаваме и склад. Магазинът е на партер.", False),
        ("garage", "Гараж. Магазинът е на партер.", False),
        ("agency-office", "Офисът ни. Офисът е на партер.", False),
        ("garage-alt", "Към магазина има гараж. Магазинът е на партер.", True),
    ):
        yield "floor", name, want, without(text)
    for name, text, want in (
        ("actual", "Цената е с ДДС.", True),
        ("other-charge", "Цената е с ДДС. Само за паркинга.", False),
        ("other-site", "За съседен магазин. Цената е с ДДС.", False),
        ("pricing", "Цена за цялото помещение. Наемът е без ДДС.", True),
        ("obsolete", "Цената е с ДДС. Офертата е свалена.", False),
        ("foreign", "Гаражът се отдава отделно. Цената е без ДДС.", False),
    ):
        yield "vat", name, want, without_vat(text)
    for name, text, want in (
        ("same-street", "Адрес на магазина: ул. Примерна.", True),
        ("different", "Адрес на магазина: ул. Втора.", False),
        ("different-office", "Адрес на офиса: ул. Втора.", False),
        ("different-bldg", "Адрес на сградата: ул. Втора №8.", False),
        ("different-full", "Адрес на имота: улица Втора.", False),
        ("different-numbered", "Адрес на имота: ул. 345.", False),
        ("different-prose", "Адрес на обекта: ул. Втора, гр. София.", False),
        ("same-number", "Адрес на обекта: ул. Примерна №8.", True),
        ("agency", "За информация адрес на нашия офис: ул. Втора №8.", True),
    ):
        yield "street", name, want, dict(description=text)


def evaluate():
    report = Counter()
    for field, name, want, params in challenges():
        facts, geo = probe(**params)
        yes = bool(
            facts
            and (
                "street_label" in facts
                if field == "street"
                else "value" in facts[field]
                if field in ("floor", "vat")
                else True
            )
        )
        report[
            field, "TP" if yes and want else "FP" if yes else "FN" if want else "TN"
        ] += 1
    return {f"{k[0]}_{k[1]}": v for k, v in sorted(report.items())}
