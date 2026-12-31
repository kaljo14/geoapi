"""Private diagnostic for ads with a floor mention and no labelled level.

The only retained description features are coarse grammar tags. Never
retain free text, actual numbers or names. A grammar tag is not a label.
"""
import argparse
from collections import Counter
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import re

from cohorts import digest, key, read, shop
from combined import checked
from grammar import priorities
from metrics import render

TERMS = {
    "G": "партер|партера|партерът",
    "G_ADJ": "партер(?:ен|на|но|ни|ния|ният|ната|ното|ните)",
    "BASE": "сутерен.*|мазе.*|подзем.*",
    "HALF": "полусутерен.*|надпартер.*|полуподзем.*|полупартер.*|мецанин.*",
    "FLOOR": "етаж|етажът|ет",
    "STOREYS": "етажа|етажи.*|.*етаж.*",
    "ONE": "първ.*",
    "ORDINAL": "втори.*|трети.*|четвърти.*|пети.*|шести.*|седми.*|осми.*|девети.*",
    "LEVEL": "ниво.*|нива.*|галерия.*",
    "PLURAL": "помещения|помещенията|обекти.*|офиси.*|магазини.*|складове.*",
    "MORE": "два.*|две.*|три|четири|няколко|различн.*|всички",
    "RETAIL": "магазин.*|супермаркет.*",
    "OFFICE": "офис.*|кантор.*|кабинет.*",
    "STORAGE": "склад.*|хале.*",
    "FOOD": "заведение.*|ресторант.*",
    "OTHER": "гараж.*|паркинг.*|парком.*|апартамент.*|къща.*|жилище.*|асансьор.*",
    "SUBJECT": "имот.*|обект.*|помещение.*|пространство.*|бизнес.*",
    "PART": "част.*|площ.*|стая.*|стълб.*|вход.*|изход.*|подход.*|достъп.*|витрин.*",
    "BUILDING": "сград.*|блок.*|комплекс.*|кооперац.*|строителств.*",
    "CLAIM": "предлага.*|давам.*|отдава.*|продава.*|представя.*|наем.*|продажба.*",
    "LOCATED": "разполож.*|ситуир.*|намира.*|заема.*|представлява.*|състои.*|разполага.*",
    "ACTOR": "компан.*|брокер.*|агенц.*|адрес.*|контакт.*|консултант.*|тел.*",
    "REFERENCE": "метро.*|улиц.*|площад.*|булевард.*|ул|бул|спирк.*",
    "QUALIFIER": "не|няма|възмож.*|при|ако|минал.*|друг.*|отдел.*|съсед.*|бивш.*|бъде.*|стар.*",
    "ON": "на",
    "IN": "в|във",
    "WITH": "със|с|към",
    "TO": "до|близ.*|от|срещу|след",
    "IS": "е|са|се|има",
    "AND": "и|плюс|както",
    "OR": "или",
    "AREA": "кв|квм|м²|м2|м|метра",
}
WORDS = [(tag, re.compile("(?:" + pattern + ")")) for tag, pattern in TERMS.items()]
MENTION = {"G", "G_ADJ", "BASE", "HALF", "FLOOR", "STOREYS"}
TOKENS = re.compile(r"[а-яa-z0-9²]+|[.,!;:?\n+/\-–]")


def code(token):
    if token.isdigit():
        return "N"
    if token in ".,!;:?\n+/-–":
        return "END" if token in ".!;?\n" else "SEP"
    return next((tag for tag, pattern in WORDS if pattern.fullmatch(token)), "_")


def windows(text):
    tokens = [code(t) for t in TOKENS.findall(text.casefold())]
    return [" ".join(tokens[max(0, i-6):i] + ["@" + term] + tokens[i+1:i+7])
            for i, term in enumerate(tokens) if term in MENTION][:12]


def cohort(rows, records):
    return [r for r in rows if (item := records.get(key(r))) and item["result"] == "matched"
            and item["floor"]["status"] == "absent" and item["ref"].get("floor_mention")]


def observe(chosen, out):
    from recheck import AGENT, PORTALS, Reader, compare, httpx, identity, BeautifulSoup

    if (out.resolve().is_relative_to(Path(__file__).resolve().parents[1]) or out.is_symlink()
            or len(chosen) > 40 or digest(chosen) != "702fa43cac8f571ddec95ae302e819de7eee9e4264737284190129212b6de205"):
        raise ValueError("use the frozen subset and a private output")
    root, encoding = PORTALS["imot"]
    os.umask(0o077)
    with out.open("x", encoding="utf-8") as file, httpx.Client(
            headers={"User-Agent": AGENT, "Accept-Language": "bg"}, timeout=15, trust_env=False,
            follow_redirects=False) as client:
        reader = Reader(client, root=root, encoding=encoding)
        reader.delays = ()
        for n, ad in enumerate(chosen, 1):
            item = {"source": ad["source"], "id": ad["id"], "obs_id": ad["obs_id"]}
            ref = identity(ad["url"])
            if not ref or ref[0][2:] != ad["id"] or ref[0][0] != {"imot": "2", "imot_sale": "1"}[ad["source"]]:
                raise ValueError("unexpected URL")
            try:
                body = reader.fetch(ad["url"])
                status = compare(body, ad)
            except ValueError as exc:
                if str(exc) not in ("HTTP 404", "HTTP 410", "HTTP 301", "HTTP 302"):
                    raise
                status = {"result": "unavailable"}
            item["result"] = status["result"]
            if status["result"] == "matched":
                item["status"] = status["floor"]["status"]
                parts = BeautifulSoup(body, "html.parser").select(".moreInfo > .text")
                if len(parts) == 1:
                    item["windows"] = windows(parts[0].get_text(" ", strip=True))
            item["checked_at"] = datetime.now(timezone.utc).isoformat()
            print(json.dumps(item), file=file, flush=True)
            print(n, item["result"], flush=True)


def summarize(chosen, records, sample):
    available = {key(r): r for r in chosen}
    if set(available) != set(map(key, sample)) or len(chosen) != len(sample):
        raise ValueError("missing observations")
    outcomes, tags = Counter(), Counter()
    for r in sample:
        prior = records[key(r)]
        if (prior["obs_id"] != r["obs_id"] or
                datetime.fromisoformat(prior["checked_at"]) >= datetime.fromisoformat(r["checked_at"])):
            raise ValueError("wrong observation")
        outcomes[r["result"]] += 1
        kinds = {word[1:] for context in r.get("windows", []) for word in context.split() if word.startswith("@")}
        if kinds - MENTION:
            raise ValueError("unexpected tag")
        tags.update(kinds)
    return {"n": len(chosen), "sha256": digest(chosen), "pilot": sum(map(shop, chosen)),
            "outcomes": outcomes, "mentions": tags}


def flags(chosen, records, observations):
    """Rebind the diagnostic before adding review reasons. No numeric level."""
    from reading import frozen

    summarize(chosen, records, observations)
    sample = {key(r): r for r in observations}
    contexts = [{"case": i, "type": r["kind"], "windows": sample[key(r)].get("windows", [])}
                for i, r in enumerate(chosen, 1)]
    if contexts != frozen():
        raise ValueError("unexpected context inputs")
    result = {}
    for ad in chosen:
        check = sample[key(ad)]
        if check["result"] != "matched" or check["status"] != "absent":
            raise ValueError("status changed after the initial check")
        options = priorities(check["windows"], ad["kind"])
        if options["located"]:
            flag = "inspect_floor_subject" if options["subject"] else "inspect_floor_context"
            result[key(ad)] = flag
    return result


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("snapshot", type=Path)
    cli.add_argument("ledgers", type=Path)
    cli.add_argument("archive", type=Path)
    cli.add_argument("sample", type=Path)
    cli.add_argument("--live", action="store_true", help="explicit opt-in for the 40 previously checked pages")
    args = cli.parse_args()
    rows = read(args.snapshot)
    records = checked(rows, args.ledgers, args.archive)
    chosen = cohort(rows, records)
    if args.live:
        observe(chosen, args.sample)
    else:
        print(render(summarize(chosen, records, read(args.sample))), end="")
