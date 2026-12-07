"""Independent exact reference algorithms for bounded public mathematics."""
from math import gcd, isqrt


import json
from pathlib import Path

# Embedded by the Go client; loaded from the same file for report checking.
if "CATALOG" not in globals():
    CATALOG = json.loads(Path(__file__).with_name("catalog.json").read_text(encoding="utf-8"))


def prime(n):
    return n >= 2 and all(n % d for d in range(2, isqrt(n)+1))


def validate(request):
    if not isinstance(request, dict) or set(request) != {"Operation", "Args"}:
        raise ValueError("invalid request shape")
    op, args = request["Operation"], request["Args"]
    if not isinstance(op, str) or op not in CATALOG or not isinstance(args, list) or any(type(x) is not int for x in args):
        raise ValueError("unsupported operation or argument type")
    d = CATALOG[op]
    if not d["MinArgs"] <= len(args) <= d["MaxArgs"]:
        raise ValueError("invalid argument count")
    for i, value in enumerate(args):
        lo, hi = d["Bounds"][min(i, len(d["Bounds"])-1)]
        if not lo <= value <= hi:
            raise ValueError("argument outside bounds")
    rule = d["Rule"]
    valid = rule == ""
    if rule == "unit":
        n, k = args
        valid = k < n and gcd(n,k) == 1
    elif rule == "curve":
        p, a, b = args
        valid = prime(p) and a < p and b < p and (4*a**3+27*b**2) % p != 0
    elif rule == "prime":
        valid = prime(args[0])
    elif rule == "square":
        valid = len(args) == 1 + args[0]**2
    if not valid:
        raise ValueError("operation constraint failed")


def cycles(mapping):
    if set(mapping) != set(mapping.values()):
        return []
    remaining = set(mapping)
    counts = {}
    while remaining:
        start = next(iter(remaining))
        node, length = start, 0
        while node in remaining:
            remaining.remove(node)
            length += 1
            node = mapping[node]
        if node != start:
            raise ValueError("invalid permutation")
        counts[length] = counts.get(length, 0) + 1
    return [[k, counts[k]] for k in sorted(counts)]


def result(size=0, kernel=0, image=0, order=0, histogram=None, factors=None):
    return {"Size": size, "Kernel": kernel, "Image": image, "Order": order,
            "Cycles": histogram or [], "Factors": factors or []}


def expected(request):
    validate(request)
    op, args = request["Operation"], request["Args"]
    if op == "integer-factor":
        n = args[0]
        factors = []
        for d in range(2, isqrt(n)+1):
            count = 0
            while n % d == 0:
                n //= d
                count += 1
            if count:
                factors.append([d, count])
        if n > 1:
            factors.append([n, 1])
        return result(factors=factors)
    if op == "cyclic-action":
        n, k = args
        mapping = {x: k*x % n for x in range(n)}
        v, order = k, 1
        while v != 1:
            v = v*k % n
            order += 1
        return result(n, 1, n, order, cycles(mapping))
    if op == "linear-congruence":
        a,b,m = args
        return {"Solutions": [x for x in range(m) if (a*x-b) % m == 0]}
    if op == "polynomial-derivative":
        return {"Coefficients": [i*args[i] for i in range(1,len(args))] or [0]}
    if op == "polynomial-roots":
        p, *coefficients = args
        return {"Roots": [x for x in range(p)
                          if sum(c*pow(x,i,p) for i,c in enumerate(coefficients)) % p == 0]}
    if op == "matrix-det":
        from itertools import permutations
        n, *entries = args
        total = 0
        for perm in permutations(range(n)):
            term = (-1)**sum(perm[i] > perm[j] for i in range(n) for j in range(i+1,n))
            for i,j in enumerate(perm):
                term *= entries[i*n+j]
            total += term
        return {"Determinant": total}
    if op != "elliptic-double":
        raise ValueError("missing independent operation implementation")
    p, a, b = args
    roots = {}
    for y in range(p):
        roots.setdefault(y*y % p, []).append(y)
    points = [None] + [(x, y) for x in range(p) for y in roots.get((x**3+a*x+b) % p, [])]
    def double(point):
        if point is None or point[1] == 0:
            return None
        x, y = point
        slope = (3*x*x+a)*pow(2*y, -1, p) % p
        u = (slope*slope-2*x) % p
        return u, (slope*(x-u)-y) % p
    mapping = {point: double(point) for point in points}
    if not set(mapping.values()) <= set(points):
        raise ValueError("invalid curve mapping")
    return result(len(points), sum(v is None for v in mapping.values()),
                  len(set(mapping.values())), histogram=cycles(mapping))


def verify(request, actual):
    if json.dumps(actual, sort_keys=True) != json.dumps(expected(request), sort_keys=True):
        raise ValueError("Sage result does not match independent exact evidence")
