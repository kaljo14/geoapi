"""Invented HTML only. No public page, identifier or contact is required."""
import json
import unittest

from gallery import photos
from listing_fields import floor_value, vat_value
from commercial_detail import text_signals


KEY = "2m" + "0" * 14 + "1"
URL = f"https://www.imot.bg/obiava-{KEY}-dava-pod-naem-magazin-grad-sofiya-tsentar"


def panel(level="Партер от 6", vat="Не се начислява ДДС", body="", *, key=KEY, url=URL,
          heading="Дава под Наем МАГАЗИН", extra_fields="", extra_price="", amount="1 100",
          price="1100", sku=None, currency="EUR", area="52,50", district="град София, Център"):
    offer = {"@type": "Offer", "url": url, "price": price, "priceCurrency": currency,
             "itemOffered": {"@type": "Product", "sku": sku or key, "url": url,
                             "address": {"streetAddress": "ул. Грешна №3"}},
             "seller": {"@type": "Organization", "address": {"streetAddress": "ул. Тайна №42"}}}
    field = "" if level is None else f"<div>Етаж: <strong>{level}</strong></div>"
    note = "" if vat is None else f"<div>{vat}</div>"
    return f"""<link rel="canonical" href="{url}">
    <div class="obTitle"><h1>{heading}<span>Обява: {key}</span></h1></div>
    <div class="advHeader"><div class="location">{district}<div>ул. Тестова</div></div></div>
    <div class="adParams"><div>Площ: <strong>{area} m<sup>2</sup></strong></div>{field}{extra_fields}</div>
    <div class="adPrice"><div class="price"><div class="cena">{amount} €</div>{note}{extra_price}</div></div>
    <div class="moreInfo"><div class="text">{body}</div></div>
    <div class="dealer">Етаж: 12. Адрес на магазина: ул. Грешна №21. Цената е с ДДС.</div>
    <script type="application/ld+json">{json.dumps(offer)}</script>"""


def parse(*args, **kwargs):
    return photos("imot", kwargs.get("url", URL), panel(*args, **kwargs), locations=True)["location"]


class CompleteFieldTests(unittest.TestCase):
    def test_numeric_and_named(self):
        for phrase, want in (("2-ри ет. от 4", 2), ("3-ти етаж", 3), ("0", 0), (" -1 ", -1),
                             ("ПАРТЕРЕН   ЕТАЖ", 0), ("партер от 4", 0), ("Ground floor of 9", 0),
                             ("Сутерен", -1), ("Basement", -1), ("13 of 16", 13)):
            with self.subTest(phrase=phrase):
                self.assertEqual(floor_value(phrase), want)

    def test_no_prefixes(self):
        for raw in (None, True, "", "1-3", "2 / 4", "0 + 1", "3,4", "1.5", "-0", "03",
                    "Партер и сутерен", "надпартер", "полусутерен", "мазе 2", "6 от 5",
                    "Партер от 0", "Ground floor + basement", "3 от 6, офис 2", "7 етажа"):
            with self.subTest(raw=raw):
                self.assertIsNone(floor_value(raw))

    def test_vat_exact(self):
        for raw, want in (("Цената е с включено ДДС", "included"),
                          ("Цената е без ДДС.", "excluded"),
                          ("Не се начислява ДДС", "not_charged"),
                          ("Без ДДС за депозит", None), ("такса с ДДС", None),
                          ("Цената е с ДДС или без ДДС", None), ("Цена с ДДС?", None)):
            self.assertEqual(vat_value(raw), want)


class CommercialDetailTests(unittest.TestCase):
    def test_gallery_opt_in_only(self):
        self.assertEqual(photos("imot", URL, panel()), [])
        result = parse()
        self.assertEqual(set(result), {"rule", "category", "commercial", "street_hint", "generic"})
        self.assertEqual(result["commercial"], {
            "rule": "imot-commercial-v1", "kind": "Магазин", "district": "Център",
            "price": "1100.00", "area": "52.50", "floor": {"status": "structured", "value": 0},
            "attributes": {"storeys": 6},
            "vat": {"status": "structured", "value": "not_charged"}})
        self.assertNotIn("Грешна", str(result))
        self.assertNotIn("Тайна", str(result))

    def test_building_attributes_remain_distinct(self):
        fields = """<div>Строителство: <strong>Тухла</strong></div>
            <div>Година на строителство: <strong>1998 г.</strong></div>
            <div>ТЕЦ: <strong>Не</strong></div><div>Газ: <strong>Да</strong></div>"""
        result = parse("1-ви от 12", extra_fields=fields)["commercial"]
        self.assertEqual(result["floor"]["value"], 1)
        self.assertEqual(result["attributes"], {"storeys": 12, "construction": "brick",
                                               "year": 1998, "gas": True, "tec": "no"})
        for extra in (fields + fields, fields.replace("<strong>", "<strong hidden>"),
                      fields.replace("</strong>", "</strong> или друго"),
                      fields.replace("1998", "2999").replace("Тухла", "Тухла или ЕПК")
                      .replace("Не", "Не е уточнено").replace("Да", "Да след година")):
            self.assertNotIn("attributes", parse(None, extra_fields=extra)["commercial"])
        self.assertNotIn("attributes", parse("Партер от 200")["commercial"])
        self.assertNotIn("attributes", parse("7-ми от 4")["commercial"])
        self.assertNotIn("attributes", parse("1-ви от 3", body="Магазинът е на партер.")["commercial"])

    def test_scoped_construction_and_mixed_heating_label(self):
        pair = "<div>Строителство:<br><strong>Тухла</strong>, <strong>1995 г.</strong></div>"
        heating = "<div>ТEЦ:<br><strong>Лок.отопл.</strong></div>"
        other = "<div>ТЕЦ:<br><strong>Да</strong></div>"
        self.assertEqual(parse(None, extra_fields=pair + heating)["commercial"]["attributes"],
                         {"tec": "local", "construction": "brick", "year": 1995})
        for unsafe in (pair + pair, pair.replace("1995", "1995 или 2000"),
                       pair.replace("Тухла", "Офис"), pair.replace("<strong>", "<strong hidden>"),
                       pair.replace(", ", " или "), pair.replace("1995", "брокер 1995"),
                       heating + other, other.replace("Да", "Да, срещу заплащане")):
            self.assertNotIn("attributes", parse(None, extra_fields=unsafe)["commercial"])
        self.assertNotIn("year", parse(None, extra_fields=pair.replace("1995", "2999"))["commercial"]["attributes"])

    def test_commissioning_is_a_separate_claim(self):
        template = "<div>Строителство:<strong>ЕПК</strong>, <strong>Въведен в експлоатация {} г.</strong></div>"
        for dates, expected in (("1998 - 2002", [1998, 2002]), ("2006", [2006, 2006])):
            info = parse(None, extra_fields=template.format(dates))["commercial"]["attributes"]
            self.assertEqual(info, {"construction": "epk", "commissioning": expected})
        for dates in ("2002 - 1998", "1700", "2900", "2900-2999", "2006 или 2014", "през 2010"):
            result = parse(None, extra_fields=template.format(dates))["commercial"]
            self.assertNotIn("commissioning", result.get("attributes", {}))
            self.assertNotIn("year", result.get("attributes", {}))

    def test_planned_or_undated_use_never_supplies_a_completion_date(self):
        template = ("<div>Строителство:<br><strong>Тухла,</strong> {} "
                    "въведен в експлоатация <strong>{}</strong></div>")
        for timing in ("ще бъде", "предстои да бъде", ""):
            for date in (("", "2000 г.", "2999 г.") if timing else ("",)):
                prop = template.format(timing, date)
                self.assertEqual(parse(None, extra_fields=prop)["commercial"]["attributes"],
                                 {"construction": "brick"})
                mixed = prop + "<div>Година на строителство: <strong>2000 г.</strong></div>"
                self.assertNotIn("year", parse(None, extra_fields=mixed)["commercial"]["attributes"])
        for timing in ("или панел", "не е", "собственик", "съседният обект е"):
            self.assertNotIn("attributes", parse(None, extra_fields=template.format(timing, ""))["commercial"])

    def test_identity_gates(self):
        for changes in ({"sku": "other"}, {"district": "град Пловдив, Център"}, {"key": "other"},
                        {"heading": "Дава под наем ОФИС"}, {"heading": "Продава МАГАЗИН"},
                        {"price": "1050"}, {"amount": "от 1 100"}, {"area": "50 до 60"},
                        {"currency": "USD"}, {"price": None}, {"price": "NaN"},
                        {"extra_fields": "<div>Площ: <strong>60 m²</strong></div>"}):
            with self.subTest(changes=changes):
                self.assertNotIn("commercial", parse(**changes))
        other = URL + "-ul-nepoznata"
        for html in (panel(url=other), panel() + panel(), panel().replace("canonical", "alternate"),
                     panel().replace('"Product"', '"Organization"')):
            self.assertNotIn("commercial", photos("imot", URL, html, locations=True)["location"])

    def test_mixed_and_sale(self):
        key = "1o" + "0" * 14 + "2"
        url = f"https://www.imot.bg/obiava-{key}-prodava-ofis-grad-sofiya-tsentar"
        info = parse("3-ти от 5", "Цената е без ДДС", key=key, url=url, heading="Продава ОФИС")
        self.assertEqual(info["commercial"]["floor"], {"status": "structured", "value": 3})
        self.assertEqual(info["commercial"]["vat"], {"status": "structured", "value": "excluded"})

    def test_scoped_text_on_sales_and_rentals(self):
        key = "1o" + "0" * 14 + "2"
        url = f"https://www.imot.bg/obiava-{key}-prodava-ofis-grad-sofiya-tsentar"
        sale = dict(key=key, url=url, heading="Продава ОФИС")
        for statement in ("Офисът е отдаден под наем. Наемът е без ДДС.",
                          "Върху наема не се начислява ДДС.", "Наемната цена е без ДДС."):
            record = parse(None, None, statement, **sale)["commercial"]
            self.assertNotIn("value", record["vat"])
        self.assertNotIn("commercial", parse(body="Офисът вече не се продава.", **sale))
        self.assertNotIn("commercial", parse(body="Магазинът вече е отдаден под наем."))
        for text, kind, expected in (("Заведението е на партер.", "Заведение", 0),
                                     ("Складът е в сутерен.", "Склад", -1)):
            self.assertEqual(text_signals(text, kind=kind)[0], {expected})
            self.assertNotIn("value", parse(None, None, text)["commercial"]["floor"])
            self.assertEqual(parse("1", None, text)["commercial"]["floor"]["value"], 1)

    def test_price_panel_allowlist(self):
        for note in ("<span>на</span><span>месец</span>", "<span>/мес.</span>",
                     '<span>(21,00 €/m<sup>2</sup>)</span><div class="priceHistory priceHistory2">История на цената</div>'):
            self.assertIn("commercial", parse(extra_price=note))
        for note in ("<span>на</span><span>ден</span>", "<span>за 6 месеца</span>",
                     " / неделя", "<span>€ 700</span>", "<small>/ч.</small>"):
            self.assertNotIn("commercial", parse(extra_price=note))
        for suffix in (" на ден", " за седмица", " за кв.м.", " /час"):
            self.assertNotIn("commercial", parse(vat="Цената е с ДДС" + suffix))

    def test_partial_visibility_can_veto_but_cannot_supply_a_label(self):
        self.assertNotIn("commercial", parse(extra_price='<div>на ден<span hidden>menu</span></div>'))
        self.assertIn("commercial", parse(extra_price='<div>на месец<span hidden>menu</span></div>'))
        self.assertNotIn("value", parse(vat='<span hidden>друго</span>Цената е с ДДС')["commercial"]["vat"])
        for hidden in ('<template>2</template>', '<span style="color:red; opacity:0!important;">2</span>',
                       '<span style="opacity:-0.0">2</span>', '<span style="opacity:-.2">2</span>',
                       '<span style="opacity:+0e2">2</span>',
                       '<span class="invisible">2</span>'):
            self.assertNotIn("value", parse(level=hidden).get("commercial", {}).get("floor", {}))
        notice = parse(body='Обектът е капариран. <span hidden>архив</span>')
        self.assertEqual(notice["category"], "unavailable")
        self.assertNotIn("commercial", notice)
        self.assertIn("commercial", parse(body='<span hidden>Обектът е капариран.</span>Свободен.'))
        for state in ("спряна", "временно спряна", "премахната", "изтрита", "преустановена"):
            self.assertEqual(parse(body=f"Обявата е {state}.")["category"], "unavailable")
            self.assertIn("commercial", parse(body=f"Обявата не е {state}."))

    def test_duplicate_keys_and_opposing_transactions(self):
        def inject(value):
            html = panel().replace('"price":', value + ', "price":', 1)
            return photos("imot", URL, html, locations=True)["location"]
        self.assertNotIn("commercial", inject('"price":"800"'))
        self.assertEqual(inject('"businessFunction":"http://purl.org/goodrelations/v1#Sell"')["category"],
                         "unavailable")
        self.assertIn("commercial", inject('"businessFunction":{"@id":"http://purl.org/goodrelations/v1#LeaseOut"}'))

    def test_hidden_or_ambiguous_offers_cannot_leave_a_location(self):
        complete = panel(body="Сграда с идентификатор 68134.999999.99999.999.")
        cases = [
            complete.replace('"sku":', '"sku":"wrong","sku":'),
            complete.replace("<script ", "<template><script ") + "</template>",
            complete.replace("</h1>", " ОТДАДЕНО!</h1>"),
            complete.replace("</h1>", "<div>Продава МАГАЗИН</div></h1>"),
            complete.replace("</h1>", '<div class="status">Продадено!</div></h1>'),
            complete + '<script type="application/ld+json">{"@type":"Offer","sku":1,"sku":2}</script>',
        ]
        for i, body in enumerate(cases):
            with self.subTest(case=i):
                result = photos("imot", URL, body, locations=True)["location"]
                self.assertEqual(result["category"], "unavailable")
                self.assertNotIn("building", result)
                self.assertNotIn("commercial", result)

    def test_visible_conflicts_in_a_partial_description(self):
        for raw in ('<i hidden>icon</i>', '<i style="display:none ! important">icon</i>',
                    '<i style="display:none/**/">icon</i>', '<i style="content-visibility:hidden">icon</i>'):
            prose = "Магазинът е на втори етаж. Цената е без ДДС." + raw
            facts = parse(body=prose)["commercial"]
            for name in ("floor", "vat"):
                self.assertEqual(facts[name], {"status": "conflict"})
                self.assertNotIn("value", parse(None, None, prose)["commercial"][name])
            html = panel(body="Адрес на магазина: ул. Втора №8" + raw).replace("ул. Тестова", "ул. Тестова №7")
            result = photos("imot", URL, html, locations=True)["location"]
            self.assertEqual(result["category"], "conflict")
            self.assertNotIn("address", result)
        html = panel(body="Статус: продадено.").replace('class="text"', 'class="active text"')
        self.assertEqual(photos("imot", URL, html, locations=True)["location"]["category"], "unavailable")

    def test_secondary_jsonld_offer_shapes_can_only_veto(self):
        complete = panel(body="Сграда с идентификатор 68134.999999.99999.999.")
        unavailable = {"@type": "Offer", "url": URL, "availability": "SoldOut"}

        def append(obj):
            html = complete + '<script type="application/ld+json">' + json.dumps(obj) + "</script>"
            return photos("imot", URL, html, locations=True)["location"]

        for obj in (unavailable, {"@graph": unavailable}, {"@type": "Product", "offers": [unavailable]},
                    unavailable | {"@type": ["Offer"]}, unavailable | {"@type": "https://schema.org/Offer"},
                    {"@type": "Product", "sku": KEY, "offers": {"availability": "SoldOut"}}):
            result = append(obj)
            self.assertEqual(result["category"], "unavailable")
            self.assertNotIn("commercial", result)
            self.assertNotIn("building", result)
        other = append({"mainEntity": unavailable | {"url": "https://example.test/other"}})
        self.assertIn("commercial", other)
        self.assertEqual(other["category"], "building")

    def test_header_is_a_street_label_only(self):
        for field, suffix, accepted in [
                ("ул. Тестова", "ul-testova", True),
                ("бул. Цар Борис III", "bul-tsar-boris-iii", True),
                ("ул. 328", "ul-328", True),
                ("ул. 6-ти септември", "ul-6-ti-septemvri", True),
                ("ул. Липа", "ul-testova", False),
                ("ул. Тестова", "ul-ne-ul-testova", False),
                ("ул. 003", "ul-003", False),
                ("ул. 1234", "ul-1234", False),
                ("ул. Тестова 42", "ul-testova-42", False),
                ("ул. Тестова №42", "ul-testova-42", False),
                ("ул. Тестова до метро", "ul-testova-do-metro", False),
                ("ул. Офис на агенцията", "ul-ofis-na-agentsiyata", False),
                ("ул. <span hidden>Тестова</span>", "ul-testova", False),
                ("ул. Тестова</div><div>бул. Втора", "ul-testova", False)]:
            with self.subTest(field=field):
                url = URL + "-" + suffix
                page = panel(url=url).replace("ул. Тестова", field)
                detail = photos("imot", url, page, locations=True)["location"]["commercial"]
                self.assertEqual(detail.get("street_label"), field if accepted else None)

    def test_road_can_veto_a_building_without_becoming_a_display_label(self):
        body = "Идентификатор: 68134.1.2.3"
        link = URL + "-ul-testova"
        for heading in ("бул. Тестова", "ул. Друга", "ул. Тестова</div><div>пл. Друга"):
            html = panel(url=link, body=body).replace("ул. Тестова", heading)
            info = photos("imot", link, html, locations=True)["location"]
            self.assertEqual(info["category"], "conflict")
            self.assertEqual(info["road_check"], "header_conflict")
            self.assertNotIn("building", info)
            self.assertNotIn("street_label", info["commercial"])
            self.assertEqual(info["commercial"]["floor"]["value"], 0)
        clear = parse(url=link, body=body)
        self.assertEqual(clear["building"], "68134.1.2.3")
        self.assertEqual(clear["commercial"]["street_label"], "ул. Тестова")
        self.assertNotIn("review_road", clear)
        private = parse(body=body)
        self.assertEqual(private["review_road"], "ул. Тестова")
        self.assertNotIn("street_label", private["commercial"])
        self.assertNotIn("review_road", parse())
        self.assertEqual(parse(body="Адрес на магазина: бул. Тестова №17")["category"], "conflict")

    def test_multiple_primary_roads_hold_with_and_without_street_slugs(self):
        body = "Идентификатор: 68134.1.2.3"
        for heading in ("ул. Тестова</div><div>пл. Друга", "ул. Тестова и бул. Втора",
                        "ул. Тестова №17</div><div>улица Друга", "ул. Тестова №17</div> бул. Друга<div>",
                        "ул. Тестова №17</div><div><span>площад Друга</span>"):
            for url in (URL, URL + "-ul-testova"):
                with self.subTest(heading=heading, url=url):
                    html = panel(url=url, body=body).replace("ул. Тестова", heading)
                    info = photos("imot", url, html, locations=True)["location"]
                    self.assertEqual(info["category"], "conflict")
                    self.assertEqual(info["road_check"], "header_conflict")
                    self.assertNotIn("building", info)
                    self.assertNotIn("address", info)
                    self.assertEqual(info["commercial"]["floor"]["value"], 0)

    def test_explicit_competing_addresses_can_only_veto(self):
        body = "Сграда с идентификатор 68134.1.2.3"
        for clause in ("Адрес на имота: ул. Втора №17, София", "Адрес на магазина: ул. Втора №17, гр. София",
                       "Адрес на обекта: ул. Втора №17, офис 2", "Адрес на офиса: ул. Втора №17",
                       "Адрес на обекта: ул. Втора 17", "ул. Втора №17", "Не е адрес на магазина: ул. Тестова №17",
                       "Адрес на обекта: ул. Друга №17", "Адрес на обекта: ул. Втора №17, " + "А" * 250):
            for url in (URL, URL + "-ul-testova"):
                with self.subTest(clause=clause, url=url):
                    info = parse(url=url, body=body + "; " + clause)
                    self.assertEqual(info["category"], "conflict")
                    self.assertNotIn("building", info)
                    self.assertNotIn("address", info)
                    self.assertIn("road_check", info)
        clear = parse(body=body + "; Адрес на магазина: ул. Тестова №17")
        self.assertEqual(clear["address"], "ул. Тестова №17")
        self.assertEqual(clear["building"], "68134.1.2.3")
        for heading in ("ул. Тестова №17", "ул. Втора №17-19", "ул. „Втора“"):
            html = panel(body=body + "; Адрес на магазина: ул. Тестова №19").replace(
                "<div>ул. Тестова</div>", "<div>" + heading + "</div>")
            info = photos("imot", URL, html, locations=True)["location"]
            self.assertEqual(info["category"], "conflict")
            self.assertIn("road_check", info)

    def test_duplicates(self):
        info = parse("2", "Цената е с ДДС", extra_fields="<div>Етаж: <strong>3</strong></div>",
                     extra_price="<div>Цената е без ДДС</div>")
        for f in ("floor", "vat"):
            self.assertEqual(info["commercial"][f], {"status": "conflict"})

    def test_no_overwrites_from_text(self):
        info = parse("1 от 3", "Не се начислява ДДС",
                     "<p>Магазинът е на партер.</p><p>Наемът е без ДДС.</p>")
        for field in ("floor", "vat"):
            self.assertEqual(info["commercial"][field], {"status": "conflict"})
        info = parse("надпартерен", "ДДС по договаряне")
        for field in ("floor", "vat"):
            self.assertEqual(info["commercial"][field], {"status": "unparsed"})

    def test_explicit_subject(self):
        info = parse(None, None, "Магазинът е разположен на партерния етаж.<br>Цената е без ДДС.")
        self.assertEqual(info["commercial"]["floor"], {"status": "text", "value": 0})
        self.assertEqual(info["commercial"]["vat"], {"status": "text", "value": "excluded"})
        self.assertEqual(text_signals("Офисът се намира на втори етаж.")[0], {2})
        info = parse(None, None, "Магазинът е на партер. Има второ ниво.")
        self.assertEqual(info["commercial"]["floor"], {"status": "ambiguous"})

    def test_context_is_not_a_value(self):
        for description in ("Магазинът не е на партер.", "Сградата е на 6 етажа.",
                            "Вход на партер. Продават се 4 магазина на първи етаж.",
                            "Такса без ДДС.", "Комисиона с ДДС.", "Наемът е без ДДС за паркинг.",
                            "Етаж: 2-3", "Паркомясто в сутерен.", "Адрес на агенцията. Партер.",
                            '<div class="broker">Етаж: 2</div>',
                            '<div hidden>Магазинът е на партер.</div>',
                            '<script>Магазинът е на партер.</script>'):
            with self.subTest(description=description):
                info = parse(None, None, description)
                self.assertNotIn("value", info["commercial"]["floor"])
                self.assertNotIn("value", info["commercial"]["vat"])
