"""Reproduce the masked context comparison. No source or floor is asserted."""
from collections import Counter
from hashlib import sha256
import json
from pathlib import Path

from grammar import STEPS, priorities
from metrics import render

HERE = Path(__file__).parent
LABELS = {
    "ground": [2, 3, 4, 5, 11, 14, 15, 16, 17, 18, 37],
    "basement": [1, 22, 35],
    "nonunit_multiple": [6, 7, 8, 9, 10, 20, 21, 23, 24, 25, 26, 27, 29, 30, 31, 32, 33, 34, 36],
    "uncertain": [12, 13, 19, 28, 38, 39, 40],
}


def frozen():
    cases = (HERE / "review/grammar.json").read_bytes()
    if (sha256(cases).hexdigest() != "f7c981240f3643f42711162183600638d0f959f97fce05686cf830c1bdec9219" or
            sha256((HERE / "grammar.py").read_bytes()).hexdigest() !=
            "9511ad5bbc9fa617a77a13e973029e1fd42ef167a39da1ce6a535beaff14ccef"):
        raise ValueError("the independent context comparison changed")
    return json.loads(cases)


def compare(cases):
    refs = {n: ref for ref, ids in LABELS.items() for n in ids}
    if len(refs) != sum(map(len, LABELS.values())) or sorted(refs) != [c["case"] for c in cases]:
        raise ValueError("case membership changed")
    results = {step: Counter() for step in STEPS}
    tagged = Counter()
    for case in cases:
        ref = refs[case["case"]]
        tagged.update({word[1:] for context in case["windows"] for word in context.split() if word.startswith("@")})
        for stage, answer in priorities(case["windows"], case["type"]).items():
            panel = results[stage]
            panel["attempts"] += answer is not None
            if ref == "uncertain":
                panel["unresolved"] += answer is not None
            elif ref == "nonunit_multiple":
                panel["overreached"] += answer is not None
            elif answer is None:
                panel["missed_likely"] += 1
            else:
                panel["agreed" if answer == ref else "opposite"] += 1
    return {"readings": Counter(refs.values()), "mentions": tagged, "comparison": results,
            "cases": len(cases), "distinct_patterns": len({tuple(r["windows"]) for r in cases})}


if __name__ == "__main__":
    print(render(compare(frozen())), end="")
