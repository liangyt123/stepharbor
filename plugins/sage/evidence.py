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
    elif rule in ("curve", "curve-point", "curve-division", "curve-fiber"):
        p, a, b = args[:3]
        valid = prime(p) and a < p and b < p and (4*a**3+27*b**2) % p != 0
        if rule == "curve-point":
            u, v = args[3:]
            valid = valid and u < p and v < p and (v*v-u**3-a*u-b) % p == 0
        elif rule in ("curve-division", "curve-fiber"):
            valid = valid and args[3] < p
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


# Independent affine group law. Used only over the small allowlisted fields.
def curve_add(left, right, p, a):
    if left is None:
        return right
    if right is None:
        return left
    x, y = left
    u, v = right
    if x == u and (y+v) % p == 0:
        return None
    if x == u:
        slope = (3*x*x+a)*pow(2*y, -1, p) % p
    else:
        slope = (v-y)*pow((u-x) % p, -1, p) % p
    z = (slope*slope-x-u) % p
    return z, (slope*(x-z)-y) % p


def reference_subgroup(p, a, u, v):
    points = [None]
    point = (u, v)
    # Crude bound above Hasse's bound for every permitted p>=5.
    while point is not None:
        if len(points) >= 2*p+1:
            raise ValueError("subgroup exceeds finite enumeration bound")
        points.append(point)
        point = curve_add(point, (u, v), p, a)
    return points


def poly_eval(coefficients, x, p):
    value = 0
    for c in reversed(coefficients):
        value = (value*x+c) % p
    return value


def poly_mul(left, right, p):
    out = [0]*(len(left)+len(right)-1)
    for i, a in enumerate(left):
        for j, b in enumerate(right):
            out[i+j] = (out[i+j]+a*b) % p
    return out


def poly_add(left, right, p):
    out = [0]*max(len(left), len(right))
    for coefficients in (left, right):
        for i, c in enumerate(coefficients):
            out[i] = (out[i]+c) % p
    return out


def reference_interpolate(samples, p):
    # Incremental Newton interpolation, independent of Sage's implementation.
    out, basis = [0]*len(samples), [1]
    for x, y in sorted(samples.items()):
        scale = (y-poly_eval(out,x,p))*pow(poly_eval(basis,x,p), -1, p) % p
        for i, c in enumerate(basis):
            out[i] = (out[i]+scale*c) % p
        basis = poly_mul(basis, [-x,1], p)
    return out


def reference_division(p, a, b, m):
    # Short Weierstrass formulas: psi3, psi4/(2y), and
    # psi5 = psi4*psi2^3 - psi3^3 with y^2=x^3+a*x+b.
    f = [b,a,0,1]
    psi3 = [-a*a,12*b,6*a,0,3]
    h = [-8*b*b-a**3,-4*a*b,-5*a*a,20*b,5*a,0,1]
    if m == 3:
        polynomial = psi3
    elif m == 4:
        polynomial = [2*c for c in h]
    else:
        left = [32*c for c in poly_mul(poly_mul(f,f,p),h,p)]
        right = poly_mul(poly_mul(psi3,psi3,p),psi3,p)
        polynomial = poly_add(left, [-c for c in right], p)
    polynomial = [c % p for c in polynomial]
    while len(polynomial) > 1 and polynomial[-1] == 0:
        polynomial.pop()
    return polynomial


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
    if op in ("elliptic-subgroup", "elliptic-inverse-polynomial"):
        p, a, b, u, v = args
        points = reference_subgroup(p, a, u, v)
        n = len(points)
        kernel = gcd(2,n)
        inverse = (n+1)//2 if kernel == 1 else 0
        if op == "elliptic-subgroup":
            mapping = {k: 2*k % n for k in range(n)}
            return {"Size":n,"Kernel":kernel,"Image":n//kernel,
                    "InverseScalar":inverse,"Cycles":cycles(mapping),
                    "Points":[list(q) for q in points[1:]]}
        xs, ys = {}, {}
        if inverse:
            for k, (x,y) in enumerate(points[1:],1):
                z,w = points[k*inverse % n]
                ratio = w*pow(y,-1,p) % p
                if x in xs and (xs[x] != z or ys[x] != ratio):
                    raise ValueError("inconsistent inverse coordinate samples")
                xs[x], ys[x] = z, ratio
        return {"Size":n,"InverseScalar":inverse,"SampleCount":len(xs),
                "XCoefficients":reference_interpolate(xs,p),
                "YMultiplierCoefficients":reference_interpolate(ys,p)}
    if op == "elliptic-division":
        p,a,b,m = args
        coefficients = reference_division(p,a,b,m)
        return {"Coefficients":coefficients,"Roots":[x for x in range(p)
                if poly_eval(coefficients,x,p) == 0]}
    if op == "elliptic-double-fiber":
        p,a,b,target = args
        coefficients = [(a*a-4*b*target)%p,(-8*b-4*a*target)%p,
                        (-2*a)%p,(-4*target)%p,1]
        roots = set()
        for x in range(p):
            for y in range(p):
                if (y*y-x**3-a*x-b) % p == 0:
                    q = curve_add((x,y),(x,y),p,a)
                    if q is not None and q[0] == target:
                        roots.add(x)
        if any(poly_eval(coefficients,x,p) for x in roots):
            raise ValueError("inconsistent elimination evidence")
        return {"Coefficients":coefficients,"Roots":sorted(roots)}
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
