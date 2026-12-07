import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[3] / "plugins" / "sage"))
from evidence import expected, verify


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
