"""Executed with sage -python using trusted, embedded source only."""
import json
import sys
from sage.all import ZZ, Zmod, GF, EllipticCurve, PolynomialRing, matrix


def compute(request):
    validate(request)
    op, args = request["Operation"], request["Args"]
    if op == "integer-factor":
        return result(factors=[[int(p), int(e)] for p, e in ZZ(args[0]).factor()])
    if op == "cyclic-action":
        n, k = args
        ring = Zmod(n)
        multiplier = ring(k)
        mapping = {x: int(multiplier * ring(x)) for x in range(n)}
        return result(n, 1, n, int(multiplier.multiplicative_order()), cycles(mapping))
    if op == "linear-congruence":
        a,b,m = args
        ring = Zmod(m)
        return {"Solutions": [x for x in range(m) if ring(a)*ring(x) == ring(b)]}
    if op == "polynomial-derivative":
        f = PolynomialRing(ZZ, "x")(args).derivative()
        return {"Coefficients": [int(f[i]) for i in range(max(1,len(args)-1))]}
    if op == "polynomial-roots":
        p, *coefficients = args
        f = PolynomialRing(GF(p), "x")(coefficients)
        return {"Roots": list(range(p)) if f.is_zero() else sorted(int(x) for x in f.roots(multiplicities=False))}
    if op == "matrix-det":
        n, *entries = args
        return {"Determinant": int(matrix(ZZ,n,n,entries).determinant())}
    if op in ("elliptic-subgroup", "elliptic-inverse-polynomial"):
        p,a,b,u,v = args
        field = GF(p)
        curve = EllipticCurve(field,[a,b])
        generator = curve(u,v)
        n = int(generator.order())
        if not 2 <= n <= 2*p+1:
            raise ValueError("unexpected subgroup order")
        points = [k*generator for k in range(n)]
        doubled = [2*q for q in points]
        def key(q):
            return None if q.is_zero() else (int(q[0]),int(q[1]))
        mapping = {key(q):key(r) for q,r in zip(points,doubled)}
        kernel = sum(q is None for q in mapping.values())
        inverse = (n+1)//2 if kernel == 1 else 0
        if op == "elliptic-subgroup":
            return {"Size":n,"Kernel":kernel,"Image":len(set(mapping.values())),
                    "InverseScalar":inverse,"Cycles":cycles(mapping),
                    "Points":[list(key(q)) for q in points[1:]]}
        xs, ys = {}, {}
        if inverse:
            # Odd order excludes nonzero 2-torsion. Negation preserves x
            # and changes both y coordinates' signs, so y'/y depends on x.
            for q in points[1:]:
                r = inverse*q
                x,y = q[0],q[1]
                ratio = r[1]/y
                if x in xs and (xs[x] != r[0] or ys[x] != ratio):
                    raise ValueError("inconsistent inverse coordinate samples")
                xs[x],ys[x] = r[0],ratio
        ring = PolynomialRing(field,"x")
        def coefficients(samples):
            if not samples:
                return []
            polynomial = ring.lagrange_polynomial(sorted(samples.items(), key=lambda item:int(item[0])))
            return [int(polynomial[i]) for i in range(len(samples))]
        return {"Size":n,"InverseScalar":inverse,"SampleCount":len(xs),
                "XCoefficients":coefficients(xs),"YMultiplierCoefficients":coefficients(ys)}
    if op == "elliptic-division":
        p,a,b,m = args
        curve = EllipticCurve(GF(p),[a,b])
        polynomial = curve.division_polynomial(m,two_torsion_multiplicity=0)
        return {"Coefficients":[int(c) for c in polynomial.list()] or [0],
                "Roots":list(range(p)) if polynomial.is_zero() else sorted(int(x) for x in polynomial.roots(multiplicities=False))}
    if op == "elliptic-double-fiber":
        p,a,b,target = args
        field = GF(p)
        curve = EllipticCurve(field,[a,b])
        ring = PolynomialRing(field,"x")
        x = ring.gen()
        f = x**3+a*x+b
        polynomial = x**4-2*a*x*x-8*b*x+a*a-4*target*f
        roots = sorted({int(q[0]) for q in curve.points()
                        if not q.is_zero() and not (2*q).is_zero()
                        and (2*q)[0] == field(target)})
        if any(polynomial(field(r)) != 0 for r in roots):
            raise ValueError("inconsistent elimination evidence")
        return {"Coefficients":[int(polynomial[i]) for i in range(5)],"Roots":roots}
    if op != "elliptic-double":
        raise ValueError("missing Sage operation implementation")
    p, a, b = args
    curve = EllipticCurve(GF(p), [a, b])
    def key(point):
        return None if point.is_zero() else (int(point[0]), int(point[1]))
    mapping = {key(point): key(2*point) for point in curve.points()}
    size = int(curve.cardinality())
    if len(mapping) != size:
        raise ValueError("incomplete Sage enumeration")
    return result(size, sum(v is None for v in mapping.values()),
                  len(set(mapping.values())), histogram=cycles(mapping))


if __name__ == "__main__":
    raw = sys.stdin.read(4097)
    if len(raw) > 4096:
        raise ValueError("oversized request")
    request = json.loads(raw)
    actual = compute(request)
    verify(request, actual)
    print(json.dumps(actual, separators=(",", ":")))
