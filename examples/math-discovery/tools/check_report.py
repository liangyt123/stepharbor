"""Check accepted/rejected evidence from the public polynomial demo."""
import json
import sys

from sympy import Poly, Symbol, ZZ


def polynomial(values):
    if not isinstance(values, list) or not 1 <= len(values) <= 9:
        raise ValueError("invalid coefficient array")
    if any(type(v) is not int or abs(v) > 1000 for v in values):
        raise ValueError("invalid coefficient")
    return Poly.from_list(list(reversed(values)), gens=Symbol("x"), domain=ZZ)


def check(report):
    checked = 0
    for entry in report["Evidence"]:
        if entry["Status"] not in ("accepted", "rejected"):
            continue
        candidate = entry["Candidate"]
        equal = polynomial(candidate["Left"]) == polynomial(candidate["Right"])
        if equal != (entry["Status"] == "accepted"):
            raise ValueError("verification disagreement in round " + str(entry["Round"]))
        checked += 1
    return {"checked": checked}


if __name__ == "__main__":
    with open(sys.argv[1], encoding="utf-8-sig") as source:
        print(json.dumps(check(json.load(source))))
