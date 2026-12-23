"""Read a single listing's gallery when a user opens it."""
import json
import re
import sys
from urllib.parse import urljoin

import httpx
from scrape_address import AGENT, Reader, address_gallery, bg_gallery, card_photos, document, imoti_gallery

PORTALS = {
    "address": ("https://address.bg", "utf-8"),
    "bgproperties": ("https://www.bulgarianproperties.com", "iso-8859-1"),
    "imot": ("https://www.imot.bg", "cp1251"),
    "imoti": ("https://imoti.bg", "utf-8"),
    "home2u": ("https://home2u.bg", "utf-8"),
}


def photos(source, url, body):
    doc = document(body)
    if source == "address":
        images = address_gallery(doc, re.search(r"offer(\d+)/?$", url)[1])
    elif source == "bgproperties":
        images = bg_gallery(doc)
    elif source == "imot":
        code = re.search(r"/obiava-([12][a-z]\d+)-", url)[1]
        pattern = rf"https://(?:imotstatic[1-4]|cdn3)\.focus\.bg/imot/photosimotbg/[12]/\d+/+big1?/{code}_[\w-]+\.\w+"
        images = (src for tag in doc.select("img.carouselimg")
                  if re.fullmatch(pattern, src := urljoin(url, tag.get("data-src") or tag.get("src", ""))))
    elif source == "imoti":
        images = imoti_gallery(doc)
    else:
        images = (src for src in card_photos(doc, ".js__main-slides .slide__image img")
                  if src.startswith("https://home2u.skyholding.media/"))
    return list(dict.fromkeys(src for src in images if len(src) <= 2048 and ".." not in src
                              and re.fullmatch(r"https://[a-zA-Z0-9_/%().+-]+\.(?:jpe?g|png|webp|avif)", src, re.I)))


if __name__ == "__main__":
    source, url = sys.argv[1:]
    root, encoding = PORTALS[source]
    if not url.startswith(root + "/"):
        sys.exit("invalid listing origin")
    with httpx.Client(headers={"User-Agent": AGENT}, timeout=6, trust_env=False) as client:
        reader = Reader(client, root=root, encoding=encoding)
        reader.delays = ()
        print(json.dumps(photos(source, url, reader.fetch(url))))
