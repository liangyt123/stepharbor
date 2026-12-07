"""Independent exact reference algorithms for bounded public mathematics."""
from math import gcd, isqrt


def validate(request):
    if not isinstance(request, dict) or set(request) != {"Operation", "Args"}:
        raise ValueError("invalid request shape")
    op, args = request["Operation"], request["Args"]
    if not isinstance(args, list) or any(type(x) is not int for x in args):
        raise ValueError("expected integer arguments")
    if op == "integer-factor" and len(args) == 1 and 2 <= args[0] <= 1000000:
        return
    if op == "cyclic-action" and len(args) == 2:
        n, k = args
        if 2 <= n <= 4096 and 1 <= k < n and gcd(n, k) == 1:
            return
    if op == "elliptic-double" and len(args) == 3:
        p, a, b = args
        if 5 <= p <= 257 and all(p % d for d in range(2, isqrt(p)+1)) and 0 <= a < p and 0 <= b < p and (4*a**3+27*b**2) % p:
            return
    raise ValueError("unsupported operation or bounds")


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
    import json
    if json.dumps(actual, sort_keys=True) != json.dumps(expected(request), sort_keys=True):
        raise ValueError("Sage result does not match independent exact evidence")
