"""Compare offline reading priorities on masked description tags.

Neither a keyword nor a positive reading here counts as a recovered
floor. Only a source or human check can resolve the missing context.
"""
import re

STEPS = ("keyword", "single", "located", "subject")


def priorities(windows, kind):
    results = dict.fromkeys(STEPS)
    if not windows:
        return results
    labels = [word[1:] for context in windows for word in context.split() if word.startswith("@")]
    terms = [v for v in labels if v in ("G_ADJ", "G", "BASE")]
    if not terms:
        return results
    value = "basement" if terms[0] == "BASE" else "ground"
    results["keyword"] = value
    if len(terms) > 1 or any(v in labels for v in ("STOREYS", "HALF")) or labels.count("FLOOR") > 1:
        return results
    context, = [v for v in windows if "@" + terms[0] in v]
    if "QUALIFIER" in context or " OR " in context or " MORE " in context:
        return results
    results["single"] = value
    explicit = r"IS (?:LOCATED ON |ON )?|LOCATED ON "
    phrase = r"@(?:G_ADJ (?:FLOOR|LEVEL)|G|BASE)(?: |$)"
    if not re.search(r" (?:" + explicit + ")" + phrase, " " + context):
        return results
    results["located"] = value
    possible = {"Shop": "RETAIL", "Office": "OFFICE", "Склад": "STORAGE", "Заведение": "FOOD"}
    subject = "(?:SUBJECT|" + possible.get(kind, "SUBJECT") + ")"
    if re.search(" " + subject + " (?:SEP )?(?:" + explicit + ")" + phrase, " " + context):
        results["subject"] = value
    return results
