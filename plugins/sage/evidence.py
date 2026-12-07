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


# Bounded bivariate input: total degree <= 3, dense ascending x then y powers.
BIVARIATE_TERMS = [(i,j) for i in range(4) for j in range(4-i)]
SYMBOLIC_OPERATIONS = ("polynomial-multivariate", "polynomial-resultant",
                       "polynomial-groebner", "polynomial-elimination", "polynomial-system")


def symbolic_inputs(args):
    p = args[0]
    return p, [{m:c % p for m,c in zip(BIVARIATE_TERMS, a) if c % p}
               for a in (args[1:11], args[11:21])]


def encode_polys(polys):
    # Each polynomial: count followed by (x exponent, y exponent, coefficient).
    out = []
    for f in polys:
        out.append(len(f))
        for (i,j), c in sorted(f.items(), reverse=True):
            out.extend((i,j,c))
    return out


def decode_polys(raw, p, count):
    if not isinstance(raw,list) or len(raw) > 8192 or any(type(v) is not int for v in raw):
        raise ValueError("invalid symbolic evidence array")
    out, pos = [], 0
    while pos < len(raw):
        n = raw[pos]
        pos += 1
        if not 0 <= n <= 128 or pos+3*n > len(raw) or len(out) >= count:
            raise ValueError("symbolic evidence exceeds bounds")
        f = {}
        for _ in range(n):
            i,j,c = raw[pos:pos+3]
            pos += 3
            if min(i,j) < 0 or i+j > 32 or not 0 < c < p or (i,j) in f:
                raise ValueError("invalid polynomial term")
            f[i,j] = c
        out.append(f)
    if encode_polys(out) != raw:
        raise ValueError("noncanonical symbolic evidence")
    return out


def add_terms(f, g, p, shift=(0,0), scale=1):
    out = dict(f)
    for (i,j), c in g.items():
        m = (i+shift[0],j+shift[1])
        value = (out.get(m,0)+scale*c) % p
        if value:
            out[m] = value
        else:
            out.pop(m,None)
    return out


def multiply_terms(f, g, p):
    out = {}
    for m,c in f.items():
        out = add_terms(out,g,p,m,c)
    return out


def divides(a,b):
    return a[0] <= b[0] and a[1] <= b[1]


def reduce_terms(f, basis, p):
    # We only check normal forms; never construct a second Groebner engine.
    f = dict(f)
    for _ in range(4096):
        if not f:
            return True
        m = max(f)
        for g in basis:
            n = max(g)
            if divides(n,m):
                f = add_terms(f,g,p,(m[0]-n[0],m[1]-n[1]),-f[m])
                if len(f) > 4096 or any(i+j > 128 for i,j in f):
                    raise ValueError("normal form verification budget exceeded")
                break
        else:
            return False
    raise ValueError("normal form verification budget exceeded")


def verify_groebner(request, actual):
    p, inputs = symbolic_inputs(request["Args"])
    elimination = request["Operation"] == "polynomial-elimination"
    if not isinstance(actual,dict) or set(actual) != ({"Basis","Witnesses","Eliminated"} if elimination else {"Basis","Witnesses"}):
        raise ValueError("wrong symbolic result shape")
    basis = decode_polys(actual["Basis"],p,16)
    lifts = decode_polys(actual["Witnesses"],p,32)
    if len(lifts) != 2*len(basis) or any(not f for f in basis):
        raise ValueError("invalid basis or witness count")
    leaders = [max(f) for f in basis]
    if leaders != sorted(set(leaders),reverse=True):
        raise ValueError("noncanonical basis order")
    for k,f in enumerate(basis):
        m = leaders[k]
        if f[m] != 1 or any(divides(n,t) for t in f for j,n in enumerate(leaders)
                            if j != k or t != m):
            raise ValueError("basis is not monic and reduced")
        combined = add_terms(multiply_terms(lifts[2*k],inputs[0],p),
                             multiply_terms(lifts[2*k+1],inputs[1],p),p)
        if combined != f:
            raise ValueError("basis membership witness failed")
    if any(not reduce_terms(f,basis,p) for f in inputs):
        raise ValueError("input ideal not contained in basis ideal")
    for k,f in enumerate(basis):
        a = leaders[k]
        for j in range(k):
            b = leaders[j]
            lcm = (max(a[0],b[0]),max(a[1],b[1]))
            s = add_terms({},f,p,(lcm[0]-a[0],lcm[1]-a[1]))
            s = add_terms(s,basis[j],p,(lcm[0]-b[0],lcm[1]-b[1]),-1)
            if not reduce_terms(s,basis,p):
                raise ValueError("Buchberger criterion failed")
    if elimination and decode_polys(actual["Eliminated"],p,16) != [f for f in basis if all(i == 0 for i,j in f)]:
        raise ValueError("incorrect elimination basis")


def reference_resultant(f,g,p):
    from itertools import permutations
    if not f or not g:
        return [0]
    m,n = max(i for i,j in f),max(i for i,j in g)
    def blocks(poly,degree):
        return [[poly.get((i,j),0) for j in range(4)] for i in range(degree,-1,-1)]
    rows = []
    for poly,degree,repeats in ((f,m,n),(g,n,m)):
        for i in range(repeats):
            rows.append([[0]]*i+blocks(poly,degree)+[[0]]*(repeats-1-i))
    total = [0]
    for perm in permutations(range(m+n)):
        term = [(-1)**sum(perm[i]>perm[j] for i in range(m+n) for j in range(i+1,m+n))]
        for i,j in enumerate(perm):
            term = poly_mul(term,rows[i][j],p)
        total = poly_add(total,term,p)
    while len(total)>1 and total[-1] == 0:
        total.pop()
    return total


def expected_symbolic(request):
    op,args = request["Operation"],request["Args"]
    p,(f,g) = symbolic_inputs(args)
    if op == "polynomial-multivariate":
        value = (add_terms(f,g,p) if args[-1] == 0 else
                 add_terms(f,g,p,scale=-1) if args[-1] == 1 else multiply_terms(f,g,p))
        return {"Polynomial":encode_polys([value])}
    if op == "polynomial-resultant":
        return {"Coefficients":reference_resultant(f,g,p)}
    if op == "polynomial-system":
        def evaluate(poly,x,y):
            return sum(c*pow(x,i,p)*pow(y,j,p) for (i,j),c in poly.items()) % p
        return {"Solutions":[[x,y] for x in range(p) for y in range(p)
                             if not evaluate(f,x,y) and not evaluate(g,x,y)]}
    raise ValueError("Groebner evidence requires membership witnesses")


def expected(request):
    validate(request)
    op, args = request["Operation"], request["Args"]
    if op in SYMBOLIC_OPERATIONS:
        return expected_symbolic(request)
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
    validate(request)
    if request["Operation"] in ("polynomial-groebner", "polynomial-elimination"):
        verify_groebner(request, actual)
        return
    if json.dumps(actual, sort_keys=True) != json.dumps(expected(request), sort_keys=True):
        raise ValueError("Sage result does not match independent exact evidence")
