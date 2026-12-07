import sys
import unittest
from pathlib import Path

sys.path.insert(0,str(Path(__file__).resolve().parents[3]/"plugins"/"sage"))
from evidence import BIVARIATE_TERMS, expected, verify, encode_polys


def request(op,f,g,p=7,mode=None):
    args = [p]+[h.get(m,0) for h in (f,g) for m in BIVARIATE_TERMS]
    if mode is not None:
        args.append(mode)
    return {"Operation":op,"Args":args}


class SymbolicEvidenceTest(unittest.TestCase):
    def test_arithmetic_and_resultant(self):
        f,g = {(1,0):1,(0,1):1},{(1,0):1,(0,1):-1}
        r = request("polynomial-multivariate",f,g,mode=2)
        self.assertEqual(expected(r),{"Polynomial":[2,2,0,1,0,2,6]})
        verify(r,expected(r))
        r = request("polynomial-resultant",f,g)
        self.assertEqual(expected(r),{"Coefficients":[0,5]})
        self.assertEqual(expected(request("polynomial-resultant",{},g)),{"Coefficients":[0]})
        self.assertEqual(expected(request("polynomial-resultant",{(0,1):1},{(0,0):2})),{"Coefficients":[1]})
        self.assertEqual(expected(request("polynomial-resultant",{(0,1):1},g)),{"Coefficients":[0,1]})
        with self.assertRaises(ValueError):
            verify(r,{"Coefficients":[0,2]})

    def test_groebner_membership_and_elimination(self):
        # f=x-y, g=x^2-1, basis x-y, y^2-1, second witness g-(x+y)*f.
        f,g = {(1,0):1,(0,1):6},{(2,0):1,(0,0):6}
        h = {(0,2):1,(0,0):6}
        r = request("polynomial-elimination",f,g)
        actual = {"Basis":encode_polys([f,h]),
                  "Witnesses":encode_polys([{(0,0):1},{},{(1,0):6,(0,1):6},{(0,0):1}]),
                  "Eliminated":encode_polys([h])}
        verify(r,actual)
        for field in actual:
            with self.assertRaises(ValueError):
                verify(r,dict(actual,**{field:[]}))
        # The original generators are not a Groebner basis: reducedness fails.
        with self.assertRaises(ValueError):
            verify(request("polynomial-groebner",f,g),{"Basis":encode_polys([g,f]),
                "Witnesses":encode_polys([{}, {(0,0):1},{(0,0):1},{}])})

    def test_zero_unit_and_rational_solutions(self):
        zero = request("polynomial-groebner",{}, {})
        verify(zero,{"Basis":[],"Witnesses":[]})
        unit = request("polynomial-groebner",{}, {(0,0):2})
        verify(unit,{"Basis":[1,0,0,1],"Witnesses":[0,1,0,0,4]})
        with self.assertRaises(ValueError):
            verify(unit,{"Basis":[],"Witnesses":[]})
        r = request("polynomial-system",{(1,0):1,(0,1):6},{(0,2):1,(0,0):6})
        self.assertEqual(expected(r),{"Solutions":[[1,1],[6,6]]})
        verify(r,expected(r))
        for bad in (request("polynomial-system",{}, {},p=37),
                    request("polynomial-resultant",{}, {},p=9),
                    request("polynomial-multivariate",{}, {},mode=3)):
            with self.assertRaises(ValueError):
                verify(bad,{})

    def test_buchberger_criterion(self):
        # Monic reduced pair whose S-polynomial is nonzero modulo the pair.
        f,g = {(2,0):1,(0,1):1},{(1,1):1,(0,0):1}
        r = request("polynomial-groebner",f,g)
        with self.assertRaisesRegex(ValueError,"Buchberger"):
            verify(r,{"Basis":encode_polys([f,g]),
                      "Witnesses":encode_polys([{(0,0):1},{},{},{(0,0):1}])})
