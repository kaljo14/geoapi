"""Small, review-only location signals from public Imot property sections."""
import json
import math
import re
from urllib.parse import urlsplit

from lxml import etree

RULE = "imot-property-v1"
STREET = r"(?:ул(?:ица)?|бул(?:евард)?|пл(?:ощад)?)\.?\s+"
ADDRESS = re.compile(r"(?<!\w)" + STREET + r'["„“«»\w .-]{2,65}?\s*№\s*\d{1,4}[а-яa-z]?(?!\w)', re.I)
BUILDING = re.compile(r"(?:идентификатор|кадастрален номер)\s*[:№]?\s*(68134\.\d+\.\d+\.\d+)(?!\d|\.\d)", re.I)


def property_evidence(doc, url):
    # A second .location belongs to the agency. Ignore all contacts, page-wide
    # coordinates, recommendations and generic Organization JSON-LD.
    locations = doc.xpath('(//div[@class="location"])[1]')
    heading = " ".join(locations[0].itertext()).strip() if locations else ""
    if not heading.startswith("град София,"):
        heading = ""
    description = doc.xpath('(//div[@class="moreInfo"]/div[@class="text"])[1]')
    text = " ".join(description[0].itertext()) if description else ""
    addresses, buildings, points = set(), set(), set()
    for line in [heading, *re.split(r"[;!\n]", text)]:
        if re.search(r"контакт|агенция|брокер|в близост|до\s+(?:ул|бул)|срещу|нашият? офис", line, re.I):
            continue
        addresses.update(" ".join(a.split()) for a in ADDRESS.findall(line))
        buildings.update(BUILDING.findall(line))
    generic = False
    for raw in doc.xpath('//script[@type="application/ld+json"]/text()'):
        try:
            data = json.loads(raw)
        except (ValueError, RecursionError):
            continue
        for item in data if isinstance(data, list) else [data]:
            if not isinstance(item, dict):
                continue
            if item.get("@type") in ("Organization", "RealEstateAgent"):
                generic |= bool(item.get("address"))
                continue
            if item.get("@type") == "Offer":
                item = item.get("itemOffered")
            if not isinstance(item, dict) or item.get("@type") not in ("Apartment", "House", "Residence", "Accommodation"):
                continue
            if item.get("url") != url:
                continue
            addr = item.get("address")
            if isinstance(addr, dict) and isinstance(addr.get("streetAddress"), str):
                addresses.update(ADDRESS.findall(addr["streetAddress"]))
            geo = item.get("geo")
            if isinstance(geo, dict):
                try:
                    lat, lng = float(geo["latitude"]), float(geo["longitude"])
                except (KeyError, TypeError, ValueError, OverflowError):
                    continue
                if math.isfinite(lat) and math.isfinite(lng) and 42.55 < lat < 42.86 and 23.1 < lng < 23.65:
                    points.add((lng, lat))
    hint = bool(re.search(r"-(?:ul|bul|bl|pl)-", urlsplit(url).path) or re.search(STREET, heading + " " + text, re.I))
    result = {"rule": RULE, "street_hint": hint, "generic": generic}
    if max(map(len, (addresses, buildings, points))) > 1:
        return dict(result, category="conflict")
    if buildings:
        result["building"] = buildings.pop()
    if addresses:
        result["address"] = addresses.pop()
    if points:
        result["point"] = points.pop()
    return dict(result, category=next((k for k in ("building", "address", "point") if k in result),
                                      "street" if hint else "generic" if generic else "missing"))


def evidence(body, url):
    doc = etree.HTML(body.encode("utf-8"), parser=etree.HTMLParser(encoding="utf-8", no_network=True))
    if doc is None or not doc.xpath('//*[@class="obTitle"]//h1'):
        raise ValueError("unexpected property page")
    return property_evidence(doc, url)
