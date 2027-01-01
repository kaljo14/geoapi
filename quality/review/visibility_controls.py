"""Second held-back failure modes from review of the transaction change."""
from collections import Counter

from review.availability_controls import probe


def checks():
    for style in ("display:none ! important", "visibility:hidden ! important", "display:none/**/",
                  "display:/*disabled*/none", "display:none; color: black", "content-visibility:hidden",
                  "opacity:0 ! important", "visibility: collapse ! important", "opacity:.00"):
        yield "level", False, dict(floor=f'<span style="{style}">2</span>')
    for style in ("opacity:0.2", "display:block", "visibility: visible", "content-visibility:auto"):
        yield "level", True, dict(floor=f'<span style="{style}">2</span>')

    claim = "Сграда с идентификатор 68134.999999.99999.999."
    for original, inserted in (
        ('"price": "700"', '"price": "1400", "price": "700"'),
        ('"priceCurrency": "EUR"', '"priceCurrency": "USD", "priceCurrency": "EUR"'),
        ('"sku": ', '"sku":"wrong","sku": '),
        ('"sku": ', '"sku":"wrong","sku":"wrong2","sku": '),
        ('"@type": "Product"', '"@type": "Offer", "@type": "Product"'),
        ('"@type": "Offer"', '"availability":"SoldOut","availability":"InStock","@type": "Offer"'),
        ('"@type": "Offer"', '"businessFunction":"Sell","businessFunction":"Buy","@type": "Offer"'),
        ('"@type": "Offer"', '"@type": "Offer", bad data'),
    ):
        yield "building", False, dict(sale=True, description=claim, replacements=[(original, inserted)])
    yield "building", True, dict(sale=True, description=claim)
    yield "building", True, dict(sale=True, description=claim, offer_extra={"availability": "InStock"})
    for tag in ("template", "noscript"):
        yield "building", False, dict(sale=True, description=claim, replacements=[
            ("<script type=", f"<{tag}><script type="), ("</script>", f"</script></{tag}>")])
    for script, active in (
        ('{"@type":"Offer","price":"1","price":"700"}', False),
        ('{"@type":"Offer","url":"https://example.test/other","itemOffered":{"sku":"2m777777777777777"}}', False),
        ('{"@type":"Organization","name":"Example"}', True),
    ):
        yield "building", active, dict(sale=True, description=claim, replacements=[
            ("</script>", f'</script><script type="application/ld+json">{script}</script>')])
    for heading, active in (
        (" ПРОДАДЕН!", False), ("<div>дава под наем МАГАЗИН</div>", False),
        ('<div class="status">Продадено!</div>', False),
        ('<div class="status"><b>Резервирано!</b></div>', False),
        ('<div class="status">Свободно!</div>', True),
    ):
        yield "title", active, dict(sale=True, description=claim, replacements=[
            ("</span></h1>", f"</span>{heading}</h1>")])

    for suffix in (' <i hidden>icon</i>', '<span class="dealer">other</span>'):
        for field, text, active in (
            ("road", "Адрес на магазина: ул. Втора №8", False),
            ("road", "Свободен магазин.", True),
            ("floor", "Магазинът е на втори етаж.", False),
            ("floor", "Магазинът е на партер.", True),
            ("vat", "Цената е без ДДС.", False),
            ("vat", "Цената е с ДДС.", True),
        ):
            yield field, active, dict(street="ул. Примерна №7", url_suffix="-ul-primerna",
                                      description=text + suffix)

    for text, sale, active in (
        ("Обявата е деактивирана.", False, False),
        ("Тази обява е изтекла.", True, False),
        ("Тази оферта вече е неактивна.", False, False),
        ("Обявата е закрита.", True, False),
        ("Статус: продадено.", True, False),
        ("Статус на имота: Капариран.", False, False),
        ("Статус на обявата: неактивна", False, False),
        ("Отдаден!", False, False),
        ("ОТДАДЕНО.", False, False),
        ("Вече наето!", False, False),
        ("Статус: отдаден под наем.", False, False),
        ("Статус: отдаден под наем.", True, True),
        ("Отдаден!", True, True),
        ("Статус: за продажба.", True, True),
        ("Тази обява е актуална.", True, True),
        ("Съседната обява е изтекла.", False, True),
        ("Без капаро. Статус: свободно.", False, True),
        ("Продадени 80% от магазините.", True, True),
    ):
        yield "notice", active, dict(sale=sale, description=text + "\nАдрес на магазина: ул. Примерна №7.")
    for name in ("text active", "text", "active text"):
        yield "notice", False, dict(description="Имотът е продаден.\nАдрес на магазина: ул. Примерна №7.",
                                    replacements=[('class="text"', f'class="{name}"')])


def evaluate():
    tally = Counter()
    for family, expected, params in checks():
        facts, category = probe(**params)
        if family == "level":
            accepted = facts is not None and facts["floor"].get("value") == 2
        elif family in ("floor", "vat"):
            field = (facts or {}).get(family, {})
            accepted = ("value" in field and (not expected or field["value"] == (0 if family == "floor" else "included")))
        elif family == "road":
            accepted = category == "address" if expected else category not in ("unavailable", "conflict")
        else:
            # Both the gallery location and terms must abstain on a negative.
            want = "building" if family in ("building", "title") else "address"
            accepted = bool(facts and category == want) if expected else (
                bool(facts) or category not in ("unavailable", "conflict"))
        outcome = ("TP" if expected else "FP") if accepted else ("FN" if expected else "TN")
        tally[family + "_" + outcome] += 1
    return dict(sorted(tally.items()))
