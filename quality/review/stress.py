"""Independent, invented stress cases. No portal requests or real listing data."""

from contextlib import redirect_stderr
from io import StringIO
import json
import re
from lxml import html

import scrape_address as address
import scrape_imoti as imoti
import scrape_imot as imot
import scrape_bgproperties as bg
import scrape_home2u as home
import location_evidence as geo
from cues import screen


def imoti_pair(first, second, separate=False):
    # Same template on neighbouring units. Different known levels or an
    # ambiguous level should never supply new evidence for automatic merges.
    pages = {}
    rows = []
    for i, levels in enumerate((first, second), start=1):
        key = "test" + str(i)
        rows.append(
            dict(
                offer_id=i,
                price_eur="1500.00",
                area_sqm="100.00",
                property_type="Магазин",
                neighborhood="Тест",
                floor=None,
                url=key,
            )
        )
        values = "".join(
            f'<tr class="list-terms-inline"><td>Етаж</td><td>{v}</td></tr>'
            for v in levels
        )
        words = " ".join("описание" + str(i) for i in range(60)) + (
            " различно" + str(i) if separate else ""
        )
        pages[key] = (
            f'<h2 class="breadcrumbs-custom-title2">ID: {i} имот</h2>'
            '<table><tr class="list-terms-inline"><td>Населено място</td><td>София</td></tr>'
            + values
            + '</table><div class="tdescription">'
            + words
            + "</div>"
        )
    with redirect_stderr(StringIO()):
        return len(imoti.clean(rows, pages.__getitem__, False))


def card_suffix(suffix):
    code = "2d" + "7" * 15
    body = f"""<div class="item" id="ida{code}">
        <a class="title" href="//www.imot.bg/obiava-{code}-dava-pod-naem-magazin-grad-sofiya-tsentar">
        Дава под наем МАГАЗИН<location>град София, Център</location></a>
        <div class="price">1 100 €</div><div class="info">100 кв.м, {suffix}</div></div>"""
    return imot.card(html.fromstring(body))["floor"]


def address_floor(tag):
    body = '<link rel="canonical" href="/sofia-test-offer100"><h1>Тест</h1>' + tag
    return address.detail_page(body, address.ROOT + "/sofia-test-offer100")[2]


def bg_info(price_tail, ask="1000 € /month", size="Area: 90 m²", detail=""):
    body = f"""<div class="component-property-item" data-preference-prop-id="100">
        <a class="title" href="/Shops_in_Bulgaria/AD100BG_Shop_for_rent_in_Sofia.html">Test</a>
        <span class="location">Sofia , Quarter Test</span>
        <div class="size">{size}</div><div class="type">Type of property: Shop</div>
        <div class="property-prices"><span class="new-price">{ask}</span>{price_tail}</div></div>"""
    row = bg.parse_rent(
        bg.document(body).select_one(".component-property-item"), "2026-01-01T00:00:00Z"
    )
    if detail:
        bg.enrich(
            row, f'<link rel="canonical" href="{row["url"]}"><h1>Test</h1>' + detail
        )
    return row


def home_floor(level):
    markup = f'''<article class="card-property"><div class="card-property__gallery">
        <a href="{home.BASE}property/test/"></a></div>
        <button class="js-follow" data-post-id="40"></button>
        <div class="card-property__body-meta">Test | Sofia</div>
        <div class="card-property__body-price"><strong>€ 999</strong></div>
        <div class="card-property__body-details">Area 100 m 2 {level}</div></article>'''
    return next(
        home.parse_cards(
            [address.document(markup).select_one(".card-property")],
            "Магазин",
            "2026-01-01T00:00:00Z",
        )
    )["floor"]


def headline(
    body="", header="", district="Център", extraParams="", priceAux="", extraLd=None
):
    code = "1m" + "7" * 15
    url = "https://www.imot.bg/obiava-" + code + "-prodava-magazin-grad-sofiya-tsentar"
    ld = [
        {
            "@type": "Offer",
            "url": url,
            "priceCurrency": "EUR",
            "price": "70000",
            "itemOffered": {"sku": code, "@type": "Product", "url": url},
        }
    ]
    if extraLd:
        ld.append({"@graph": [dict(ld[0], **extraLd)]})
    page = f'''<html><head><link rel="canonical" href="{url}">
        <script type="application/ld+json">{json.dumps(ld)}</script></head><body>
        <div class="ad2023"><div class="left">
        <div class="advHeader"><div class="location">град София, {district}{header}</div></div>
        <div class="adPrice"><div class="price"><div class="cena">70 000 €</div>{priceAux}</div></div>
        <div class="adParams"><div>Площ:<strong>100 m²</strong></div>{extraParams}</div>
        <div class="moreInfo"><div class="text">{body}</div></div></div>
        <div class="right"><div class="sticky"><div class="contactsBox">
        <div class="obTitle"><h1>Продава МАГАЗИН<div>град София, {district}</div><span>Обява: {code}</span></h1></div>
        </div></div></div></div></body></html>'''
    return page, url


def detected(**kw):
    evidence = geo.evidence(*headline(**kw))
    return next((k for k in ("address", "building", "point") if evidence.get(k)), None)


def detail(name, **kw):
    import commercial_detail as panel

    page, url = headline(**kw)
    record = panel.commercial_detail(html.fromstring(page), url)
    if record:
        return record.get(name, {}).get("value")


def checks():
    # Entirely invented labels and values. No source material or real requests.
    serial = "2m" + "5" * 15
    url = (
        f"https://www.imot.bg/obiava-{serial}-dava-pod-naem-magazin-grad-sofiya-tsentar"
    )
    address = "ул. Планета Зед №17"
    prefix = (
        f'<link rel="canonical" href="{url}"><div class="obTitle"><h1>Дава под Наем МАГАЗИН'
        f"<div>град София, Център</div><span>Обява: {serial}</span></h1></div>"
    )
    heading = (
        '<div class="advHeader"><div class="location">град София, Център</div></div>'
    )
    for name, value in [
        ("agency-hq", "Централен офис: " + address),
        ("contact-other-line", "За контакт! " + address),
        ("viewings", "Среща за оглед: " + address),
        ("next-door", "В съседство с " + address),
        ("proximity", "На 30 м от " + address),
        ("opposite-abbreviated", "с/у " + address),
        ("landmark", "Ориентир: " + address),
        ("negative", "Имотът не е на " + address),
        ("parking", "Паркомясто под наем на " + address),
        ("alternative", "Друг наш обект: " + address),
        ("measurement", address + " кв.м"),
        ("range", address + " до 19"),
        ("separated-letter", address + " А"),
        ("joined-unit", "Идентификатор: 68134." + ".".join(["1", "2", "3", "4"])),
        (
            "building-neighbor",
            "Съседна сграда с идентификатор: 68134." + ".".join(["1", "2", "3"]),
        ),
    ]:
        yield (
            name,
            False,
            url,
            prefix
            + heading
            + f'<div class="moreInfo"><div class="text">{value}</div></div>',
        )
    yield (
        "missing-main-location",
        False,
        url,
        prefix
        + '<div class="dealer"><div class="location">град София, '
        + address
        + "</div></div>",
    )
    yield (
        "misattributed-jsonld",
        False,
        url,
        prefix
        + heading
        + '<script type="application/ld+json">'
        + json.dumps(
            {"@type": "Apartment", "url": url, "address": {"streetAddress": address}}
        )
        + "</script>",
    )
    for name, value in [
        ("explicit-number", "Адрес на магазина: " + address),
        ("explicit-quoted", "Адрес на магазина: ул. „Планета Зед“ 17"),
    ]:
        yield (
            name,
            True,
            url,
            prefix
            + heading
            + f'<div class="moreInfo"><div class="text">{value}</div></div>',
        )


def address_pin(wrapper):
    # Generated synthetic points used only to detect mistaken acceptance.
    x, y = 42 + 2 / 3, 23 + 1 / 3
    markup = '<link rel="canonical" href="/sofia-test-offer100"><h1>Тест</h1>'
    widget = f'<map-offer :lat="{x}" :lng="{y}"></map-offer>'
    try:
        first, last, _ = address.detail_page(
            markup + wrapper.replace("WIDGET", widget),
            address.ROOT + "/sofia-test-offer100",
        )
    except ValueError:
        return None
    return True if first is not None and last is not None else None


def bg_pin(wrapper):
    x, y = 42 + 2 / 3, 23 + 1 / 3
    widget = f'<iframe data-src="https://www.google.com/maps?q={x},{y}&z=14"></iframe>'
    try:
        row = bg_info("", detail=wrapper.replace("WIDGET", widget))
    except ValueError:
        return None
    return True if row["lat"] is not None else None


def exercise(check, include_new):
    check("imoti-ambiguous-pair", imoti_pair(("1", "2"), ("3", "4")), 2)
    check(
        "imoti-alternate-levels",
        imoti_pair(("1 от 3 или 2 от 3",), ("3 от 5 или 4 от 5",)),
        2,
    )
    check("imoti-newly-eligible", imoti_pair(("Сутерен",), ("Сутерен",), True), 2)
    check("imoti-different-known", imoti_pair(("2",), ("3",)), 2)
    check("imoti-same-known", imoti_pair(("2",), ("2",)), 1)
    check("imot-zero", card_suffix("партер от 6, магазин"), 0)
    check("imot-alternate", card_suffix("партер от 6, сутерен, 2 нива"))
    check("imot-double", card_suffix("партер от 6, 2-ри ет. от 6"))
    check("imot-different-value", card_suffix("партер от 6, 2-ри етаж"))
    check("address-full", address_floor("<dt>Етаж</dt><dd>Партер</dd>"), 0)
    check(
        "address-inline-split",
        address_floor("<p>Етаж: <span>1</span> – <span>3</span></p>"),
    )
    check(
        "address-non-primary",
        address_floor('<div class="related"><dt>Етаж</dt><dd>2</dd></div>'),
    )
    check(
        "address-wrapped-range",
        address_floor("<div><span>Етаж:</span><span>1</span> и 2</div>"),
    )
    check("address-br", address_floor("<p>Етаж:<br><span>Партер</span></p>"), 0)
    check("bg-fees", bg_info("<span>maintenance with VAT</span>")["vat"], "unknown")
    check(
        "bg-old",
        bg_info('<span class="old-price">€ 2 000 (without VAT)</span>')["vat"],
        "unknown",
    )
    check("bg-both", bg_info("(with VAT or without VAT)")["vat"], "unknown")
    check(
        "bg-vat-clean",
        bg_info('<span class="old-price">€ 2 000</span>(without VAT)')["vat"],
        "excluded",
    )
    feature = '<div class="characteristic"><span class="label">Floor</span><span class="value">Basement</span></div>'
    check(
        "bg-related",
        bg_info("", detail='<div class="related">' + feature + "</div>")["floor"],
    )
    check(
        "bg-conflict", bg_info("", size="Area: 90 m² Floor: 4", detail=feature)["floor"]
    )
    check("home-duplicate", home_floor("Floor 2 Floor 4"))
    check("home-capitalized", home_floor("Floor Ground Floor"), 0)
    check("home-accessory", home_floor("Garage Floor 2"))
    check("home-office", home_floor("Floor 2 of 6 Rooms 3"), 2)
    street = "ул. „Измислени полета“ №83Б"
    addr = "Адрес на магазина: " + street
    check("geo-label", detected(body=addr), "address")
    check(
        "geo-revoked",
        detected(body="Предишно помещение:<br>" + addr + "<br>Вече не се предлага."),
    )
    check("geo-alternate", detected(body="Продаваме и друг имот:<br>" + addr))
    check("geo-district", detected(body=addr, district="Младост 1"))
    check("geo-hidden-heading", detected(header="<div hidden>" + street + "</div>"))
    check(
        "geo-heading-related",
        detected(header='<div class="related">' + street + "</div>"),
    )
    check(
        "geo-different-mention",
        detected(
            header="<div>" + street + "</div>",
            body="Този имот е на ул. „Попътен вятър“ №12.",
        ),
    )
    parcel = "68134." + ".".join(("7" * 7, "8" * 7))
    formal = (
        "Поземлен имот с идентификатор "
        + parcel
        + ", сграда с идентификатор "
        + parcel
        + ".1, със застроена площ"
    )
    check("geo-formal", detected(body=formal), "building")
    check(
        "geo-formal-excluded",
        detected(body=formal + " 200 кв.м, която не е предмет на продажбата."),
    )
    check(
        "geo-formal-demolished",
        detected(body=formal + " 200 кв.м, премахната през 2023 г."),
    )
    check("geo-formal-other", detected(body="Вариант 2:<br>" + formal + " 200 кв.м."))
    if include_new:
        check(
            "commercial-graph",
            detail(
                "floor",
                extraParams="<div>Етаж:<strong>2</strong></div>",
                extraLd={"price": "50000"},
            ),
        )
        check(
            "commercial-hidden",
            detail("floor", extraParams="<div hidden>Етаж:<strong>2</strong></div>"),
        )
        check(
            "commercial-vat-old",
            detail("vat", priceAux='<div class="old-price">Цената е с ДДС</div>'),
        )
        check(
            "commercial-vat-inline",
            detail(
                "vat", priceAux="<div>Цената е с ДДС</div><span>Цената е без ДДС</span>"
            ),
        )
        check(
            "commercial-district",
            detail(
                "floor",
                district="Младост 1",
                extraParams="<div>Етаж:<strong>2</strong></div>",
            ),
        )

    for kind, fn in [("address", address_pin), ("bg", bg_pin)]:
        for label, wrap, expected in [
            ("primary", "WIDGET", True),
            ("double", "WIDGET WIDGET", None),
            ("hidden", "<div hidden>WIDGET</div>", None),
            ("related", '<div class="related">WIDGET</div>', None),
            ("agency", '<div class="agency">WIDGET</div>', None),
        ]:
            check(kind + "-pin-" + label, fn(wrap), expected)
    check(
        "address-hidden-child",
        address_floor("<dt>Етаж</dt><dd><span hidden>3</span></dd>"),
    )
    check(
        "address-duplicate-dd",
        address_floor("<dl><dt>Етаж</dt><dd>2</dd><dd>5</dd></dl>"),
    )
    check("address-range-dd", address_floor("<dt>Етаж</dt><dd>1</dd> – <dd>3</dd>"))
    check(
        "bg-hidden-child",
        bg_info(
            "",
            detail='<div class="characteristic"><span class="label">Floor</span><span class="value" hidden>Basement</span></div>',
        )["floor"],
    )
    check(
        "bg-alternate-value",
        bg_info(
            "",
            detail='<div class="characteristic"><span class="label">Floor</span><span class="value">2</span> to <span class="value">5</span></div>',
        )["floor"],
    )
    check("bg-comment-vat", bg_info("<!--with VAT-->")["vat"], "unknown")
    check("imot-negative-next-level", card_suffix("партер от 6, -1-ви ет. от 6"))
    check("imot-two-levels-words", card_suffix("партер от 6, две нива"))
    check("imot-next-conjunction", card_suffix("партер от 6, и втори етаж"))

    if include_new:
        check(
            "commercial-hidden-floor-child",
            detail(
                "floor",
                extraParams="<div>Етаж:<strong><span hidden>4</span></strong></div>",
            ),
        )
        check(
            "commercial-hidden-vat-child",
            detail("vat", priceAux="<div><span hidden>Цената е с ДДС</span></div>"),
        )
        check(
            "commercial-html-comment-floor",
            detail(
                "floor",
                extraParams="<div>Етаж:<strong>2</strong><!-- split --> и 3</div>",
            ),
        )
        check(
            "commercial-text-floor-alt",
            detail("floor", body="Обектът е на партер.<br>И втори етаж."),
        )
        check("commercial-text-question", detail("floor", body="Обектът е на партер?"))
        check(
            "commercial-text-vat-revoked",
            detail("vat", body="Цената е с ДДС.<br>Тази информация не важи."),
        )
        check(
            "commercial-text-proposed",
            detail("vat", body="Пример за наем:<br>първа година<br>Наемът е без ДДС."),
        )
        for tag, body in [
            ("range", "Лице: 8 м. до 14 м."),
            ("conditional", "Лице: 8 м. ако обектите бъдат разделени."),
            ("example", "Примерна площ на съседен обект. Вижте. Лице: 10 м."),
            ("explicit", "Улично лице: 8 м."),
            ("confirmed", "Лице: 8 м."),
        ]:
            v = screen(body, market="rent", area="91")
            check(
                "commercial-cue-" + tag,
                (v.get("frontage_m") or {}).get("value"),
                "8" if tag in ("explicit", "confirmed") else None,
            )

    for name, expected, url, payload in checks():
        candidate = geo.evidence(payload, url)
        inferred = any(k in candidate for k in ("address", "building", "point", "unit"))
        check(
            "address_scope-" + name,
            True if inferred else None,
            True if expected else None,
        )
