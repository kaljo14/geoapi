"""Read detail galleries, reusing robots rules and connections within a batch."""
import json
import os
import re
import sys
from urllib.parse import urljoin

import httpx
from lxml import etree
from scrape_address import AGENT, Reader
from location_evidence import property_evidence, RULE
from commercial_detail import commercial_detail

PORTALS = {
    "address": ("https://address.bg", "utf-8"),
    "bgproperties": ("https://www.bulgarianproperties.com", "iso-8859-1"),
    "imot": ("https://www.imot.bg", "cp1251"),
    "imoti": ("https://imoti.bg", "utf-8"),
    "home2u": ("https://home2u.bg", "utf-8"),
}


def photos(source, url, body, *, locations=False):
    # Parse in libxml2 without building a Python object for every tag.
    doc = etree.HTML(body.encode("utf-8"), parser=etree.HTMLParser(encoding="utf-8", no_network=True))
    if doc is None:
        return []
    title = doc.xpath("normalize-space(//title)")
    if doc.xpath("//*[@id='challenge-form' or @id='cf-challenge-running']") or re.match(
            r"just a moment|access denied|captcha|attention required", title, re.I):
        raise ValueError("challenge page")
    if source == "address":
        key = re.search(r"offer(\d+)/?$", url)[1]
        images = (src for src in doc.xpath("//a[contains(concat(' ',normalize-space(@class),' '),' image ')]/@href")
                  if re.match(rf"https://address\.bg/storage/uploads/offers/\d+/{key}/1000x666/", src))
    elif source == "bgproperties":
        links = doc.xpath("//*[contains(concat(' ',normalize-space(@class),' '),' property-gallery ')]"
                          "//*[@data-icon-type='image']/@href")
        images = (src.split("#")[0] for src in links
                  if src.startswith("https://static.bulgarianproperties.com/property-images/"))
    elif source == "imot":
        code = re.search(r"/obiava-([12][a-z]\d+)-", url)[1]
        pattern = rf"https://(?:imotstatic[1-4]|cdn3)\.focus\.bg/imot/photosimotbg/[12]/\d+/+big1?/{code}_[\w-]+\.\w+"
        images = (src for tag in doc.xpath("//img[contains(concat(' ',normalize-space(@class),' '),' carouselimg ')]")
                  if re.fullmatch(pattern, src := urljoin(url, tag.get("data-src") or tag.get("src", ""))))
    elif source == "imoti":
        links = doc.xpath("//a[@data-fancybox='gallery']/@href")
        images = (src for href in links if (src := urljoin("https://imoti.bg/", href)).startswith("https://imoti.bg/assets/offers/large/"))
    else:
        tags = doc.xpath("//*[contains(concat(' ',normalize-space(@class),' '),' js__main-slides ')]"
                         "//*[contains(concat(' ',normalize-space(@class),' '),' slide__image ')]//img")
        images = (src for tag in tags for attr in ("data-lazy-src", "data-src", "src")
                  if (src := tag.get(attr, "")).startswith("https://home2u.skyholding.media/"))
    urls = list(dict.fromkeys(src for src in images if len(src) <= 2048 and ".." not in src
                              and re.fullmatch(r"https://[a-zA-Z0-9_/%().+-]+\.(?:jpe?g|png|webp|avif)", src, re.I)))

    if locations and source == "imot" and "-grad-sofiya" in url:
        info = (property_evidence(doc, url) if doc.xpath('//*[@class="obTitle"]//h1')
                else {"rule": RULE, "category": "unavailable"})
        if info["category"] != "unavailable":
            detail = commercial_detail(doc, url)
            if detail:
                if info["category"] == "conflict":
                    detail.pop("street_label", None)
                info["commercial"] = detail
        return {"photos": urls, "location": info}
    return urls


def process_batch(source, reader, lines, *, locations=False):
    for line in lines:
        url = json.loads(line)
        try:
            result = photos(source, url, reader.fetch(url), locations=locations)
        except (ValueError, TypeError, KeyError, IndexError) as error:
            # Let the worker back off on throttling, challenges and outages.
            if isinstance(error, ValueError) and str(error) not in ("HTTP 404", "HTTP 410", "HTTP 301", "HTTP 302"):
                print("null", flush=True)
                return
            result = []
            if locations and source == "imot" and "-grad-sofiya" in url:
                result = {"photos": [], "location": {"rule": RULE, "category": "unavailable"}}
        print(json.dumps(result), flush=True)


if __name__ == "__main__":
    source, url = sys.argv[1:3]
    locations = sys.argv[3:] == ["--locations"]
    root, encoding = PORTALS[source]
    if url != "--batch" and not url.startswith(root + "/"):
        sys.exit("invalid listing origin")
    with httpx.Client(headers={"User-Agent": AGENT}, timeout=6, trust_env=False) as client:
        reader = Reader(client, root=root, encoding=encoding)
        reader.delays = ()
        if url == "--batch":
            os.nice(10)
            process_batch(source, reader, sys.stdin, locations=locations)
        else:
            print(json.dumps(photos(source, url, reader.fetch(url), locations=locations)))
