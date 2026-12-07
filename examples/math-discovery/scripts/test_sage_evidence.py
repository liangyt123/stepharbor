import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[3] / "plugins" / "sage"))
from evidence import CATALOG, expected, verify


class SageEvidenceTest(unittest.TestCase):
    def test_exact_operations(self):
        req = {"Operation": "cyclic-action", "Args": [7,4]}
        actual = expected(req)
        self.assertEqual(actual["Order"], 3)
        self.assertEqual(actual["Cycles"], [[1,1],[3,2]])
        verify(req, actual)
        actual["Order"] = 2
        with self.assertRaises(ValueError):
            verify(req, actual)
        self.assertEqual(expected({"Operation":"integer-factor","Args":[84]})["Factors"], [[2,2],[3,1],[7,1]])
        odd = expected({"Operation":"elliptic-double","Args":[5,1,1]})
        self.assertEqual(odd["Size"], 9)
        self.assertEqual(odd["Kernel"], 1)
        self.assertEqual(odd["Image"], 9)
        self.assertEqual(sum(a*b for a,b in odd["Cycles"]), 9)
        even = expected({"Operation":"elliptic-double","Args":[7,0,1]})
        self.assertGreater(even["Kernel"], 1)
        self.assertEqual(even["Size"], even["Kernel"] * even["Image"])
        self.assertEqual(even["Cycles"], [])

    def test_elliptic_subgroup_and_inverse(self):
        from evidence import curve_add, poly_eval
        odd = {"Operation":"elliptic-subgroup","Args":[7,0,3,1,2]}
        subgroup = expected(odd)
        self.assertEqual(subgroup["Size"],13)
        self.assertEqual(subgroup["InverseScalar"],7)
        self.assertEqual(subgroup["Kernel"],1)
        verify(odd,subgroup)
        request = dict(odd, Operation="elliptic-inverse-polynomial")
        inverse = expected(request)
        self.assertEqual(inverse["SampleCount"],6)
        for x,y in subgroup["Points"]:
            preimage = (poly_eval(inverse["XCoefficients"],x,7),
                        y*poly_eval(inverse["YMultiplierCoefficients"],x,7)%7)
            self.assertEqual(curve_add(preimage,preimage,7,0),(x,y))
        verify(request,inverse)
        inverse["XCoefficients"][0] = (inverse["XCoefficients"][0]+1)%7
        with self.assertRaises(ValueError):
            verify(request,inverse)
        even = {"Operation":"elliptic-subgroup","Args":[7,0,1,3,0]}
        self.assertEqual(expected(even),{"Size":2,"Kernel":2,"Image":1,
                        "InverseScalar":0,"Cycles":[],"Points":[[3,0]]})
        self.assertEqual(expected(dict(even,Operation="elliptic-inverse-polynomial")),
                         {"Size":2,"InverseScalar":0,"SampleCount":0,
                          "XCoefficients":[],"YMultiplierCoefficients":[]})

    def test_division_and_elimination(self):
        for m in (3,4,5):
            request = {"Operation":"elliptic-division","Args":[7,0,3,m]}
            actual = expected(request)
            self.assertEqual(len(actual["Coefficients"]),{3:5,4:7,5:13}[m])
            self.assertEqual(actual["Coefficients"][-1],{3:3,4:2,5:5}[m])
            verify(request,actual)
            with self.assertRaises(ValueError):
                verify(request,dict(actual,Coefficients=[0]))
        request = {"Operation":"elliptic-double-fiber","Args":[7,0,3,1]}
        actual = expected(request)
        self.assertEqual(actual["Coefficients"],[2,4,0,3,1])
        self.assertEqual(len(actual["Roots"]),1)
        verify(request,actual)
        for op,args in (("elliptic-subgroup",[7,0,3,1,1]),
                        ("elliptic-subgroup",[7,0,3,7,2]),
                        ("elliptic-inverse-polynomial",[7,0,0,0,0]),
                        ("elliptic-division",[5,1,1,5]),
                        ("elliptic-division",[7,0,3,6]),
                        ("elliptic-double-fiber",[7,0,3,7])):
            with self.assertRaises(ValueError):
                expected({"Operation":op,"Args":args})

    def test_reject_unbounded_and_singular(self):
        for req in ({"Operation":"eval","Args":[1]}, {"Operation":"elliptic-double","Args":[5,0,0]},
                    {"Operation":"cyclic-action","Args":[8,2]}, {"Operation":"integer-factor","Args":[True]}):
            with self.assertRaises(ValueError):
                expected(req)

    def test_catalog_exact_symbolic_and_finite_results(self):
        cases = [
            ("linear-congruence", [6,4,10], {"Solutions":[4,9]}),
            ("linear-congruence", [2,1,6], {"Solutions":[]}),
            ("polynomial-derivative", [3,2,5], {"Coefficients":[2,10]}),
            ("polynomial-derivative", [3], {"Coefficients":[0]}),
            ("polynomial-roots", [7,-1,0,1], {"Roots":[1,6]}),
            ("polynomial-roots", [5,0,0], {"Roots":[0,1,2,3,4]}),
            ("matrix-det", [2,1,2,3,4], {"Determinant":-2}),
            ("matrix-det", [2,1,2,2,4], {"Determinant":0}),
        ]
        for op,args,want in cases:
            with self.subTest(op=op,args=args):
                req = {"Operation":op,"Args":args}
                self.assertEqual(expected(req),want)
                self.assertEqual(set(CATALOG[op]["Outputs"]),set(want))
                verify(req,want)
                with self.assertRaises(ValueError):
                    verify(req, {})
        for op,args in (("polynomial-roots",[9,1]),("matrix-det",[2,1,2,3]),
                        ("linear-congruence",[1,2,4097]),("polynomial-derivative",[1001])):
            with self.assertRaises(ValueError):
                expected({"Operation":op,"Args":args})
