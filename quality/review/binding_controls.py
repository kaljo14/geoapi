"""Paired transaction, visibility and Bulgarian withdrawal controls. Invented HTML only."""
from collections import Counter

from review.availability_controls import probe

GOOD_RELATIONS = "http://purl.org/goodrelations/v1#"


def checks():
    for sale, value, accepted in (
        (False, None, True), (True, None, True),
        (False, GOOD_RELATIONS + "LeaseOut", True), (True, GOOD_RELATIONS + "Sell", True),
        (False, {"@id": GOOD_RELATIONS + "LeaseOut"}, True),
        (True, {"@id": GOOD_RELATIONS + "Sell"}, True),
        (False, GOOD_RELATIONS + "Sell", False), (True, GOOD_RELATIONS + "LeaseOut", False),
        (False, {"@id": GOOD_RELATIONS + "Sell"}, False),
        (True, {"@id": GOOD_RELATIONS + "LeaseOut"}, False),
        (False, [GOOD_RELATIONS + "Sell", GOOD_RELATIONS + "LeaseOut"], False),
        (True, "https://example.test/unknown#Sell", False),
        (True, GOOD_RELATIONS + "Buy", False),
    ):
        yield "function", accepted, dict(sale=sale, offer_extra={"businessFunction": value} if value else {})

    for original, inserted in (
        ('"price": "700"', '"price": "1400", "price": "700"'),
        ('"priceCurrency": "EUR"', '"priceCurrency": "USD", "priceCurrency": "EUR"'),
        ('"sku": ', '"sku": "wrong", "sku": '),
        ('"@type": "Product"', '"@type": "Offer", "@type": "Product"'),
        ('"@type": "Offer"', '"availability":"SoldOut","availability":"InStock","@type": "Offer"'),
    ):
        yield "duplicate", False, dict(replacements=[(original, inserted)])
    yield "duplicate", True, dict(offer_extra={"availability": "InStock"})

    for visible, accepted in (
        ("на ден", False), ("за час", False), ("на кв.м", False),
        ("за нощувка", False), ("цена от 700 €", False),
        ("на месец", True), ("", True),
    ):
        yield "rate", accepted, dict(price_note=f'<div>{visible}<span hidden>menu</span></div>')
    for hidden in ('hidden', 'aria-hidden="true"', 'style="display:none"', 'class="old-price"'):
        yield "rate", True, dict(price_note=f'<span {hidden}>на ден</span>')
    yield "rate", False, dict(price_note='<span>на<span hidden>месец</span></span><i>ден</i>')

    for markup in ("<template>{}</template>", "<noscript>{}</noscript>", "<script>{}</script>",
                   '<span style="visibility: collapse">{}</span>', '<span style="opacity: 0">{}</span>',
                   '<span class="invisible">{}</span>', '<span hidden>{}</span>'):
        yield "level", False, dict(floor=markup.format("2"))
        yield "term", False, dict(vat=markup.format("Цената е с ДДС"))
    for markup in ("<span>{}</span>", '<span style="opacity: 0.9">{}</span>'):
        yield "level", True, dict(floor=markup.format("2"))
        yield "term", True, dict(vat=markup.format("Цената е с ДДС"))

    for text, sale, active in (
        ("Имотът е вече отдаден под наем.", False, False),
        ("Имотът е вече отдаден под наем.", True, True),
        ("Обявата не е активна.", True, False),
        ("Обявата е неактивна.", False, False),
        ("Офертата е вече изтекла.", True, False),
        ("Магазинът е вече продаден.", True, False),
        ("Обектът е капариран.", False, False),
        ("Капарирано!", True, False),
        ("Помещението е наето.", False, False),
        ("Помещението е наето.", True, True),
        ("Магазинът не е продаден.", True, True),
        ("Магазинът не е отдаден под наем.", False, True),
        ("Обектът е свободен без капаро.", True, True),
        ("Обявата е активна.", False, True),
        ("Обектът е отдаден под наем на дългогодишен наемател.", True, True),
        ("Съседният имот е продаден.", False, True),
        ('Магазинът е продаден. <span hidden>ново</span>', True, False),
        ('<span hidden>Продадено!</span> Активна оферта.', True, True),
        ('Обектът е отдаден под наем.<span class="dealer">Контакт</span>', False, False),
    ):
        yield "state", active, dict(description=text, sale=sale)


def evaluate():
    tally = Counter()
    for family, expected, params in checks():
        facts, category = probe(**params)
        got = facts is not None
        if got and family in ("term", "level"):
            field = facts["vat" if family == "term" else "floor"]
            got = "value" in field
            if got and field["value"] != ("included" if family == "term" else 2):
                tally[family + "_wrong"] += 1
                continue
        if family in ("state", "function") and not expected and category not in ("unavailable", "conflict"):
            got = True
        outcome = ("TP" if expected else "FP") if got else ("FN" if expected else "TN")
        tally[family + "_" + outcome] += 1
    return dict(sorted(tally.items()))
