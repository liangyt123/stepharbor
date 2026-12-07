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
