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
