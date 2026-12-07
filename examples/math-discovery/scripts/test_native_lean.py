import os
import unittest
from unittest.mock import patch

import native_lean as native

IMAGE = "sha256:" + "a" * 64


class NativeLeanTest(unittest.TestCase):
    def test_statement_is_data(self):
        value = 'True\n#eval "not a command"'
        source = native.source_for(value).decode("utf-8")
        self.assertTrue(source.endswith(
            'stepharbor_native_probe "True\\n#eval \\"not a command\\""\n'))
        for bad in ("", "x\x00", "x" * (native.MAX_INPUT + 1)):
            with self.assertRaises(ValueError):
                native.source_for(bad)

    def test_isolated_command(self):
        args = native.command(IMAGE, "stepharbor-native-" + "b" * 32)
        for flag, value in (("--network", "none"), ("--cap-drop", "ALL"),
                            ("--pull", "never"), ("--user", "65534:65534"),
                            ("--memory", "4g"), ("--pids-limit", "128")):
            self.assertEqual(args[args.index(flag) + 1], value)
        self.assertIn("--read-only", args)
        self.assertNotIn("--privileged", args)
        self.assertNotIn("--mount", args)
        self.assertNotIn("-v", args)
        self.assertNotIn("lake env", args[-1])
        self.assertIn("/opt/math/lean-path", args[-1])
        self.assertIn('"$prefix/bin/lean"', args[-1])
        for bad in ("latest", "image:tag", "sha256:bad"):
            with self.assertRaises(ValueError):
                native.command(bad, "stepharbor-native-" + "b" * 32)

    def test_advisory_not_proof(self):
        raw = 'Probe.lean:1:1: info: STEPHARBOR_NATIVE {"Statement":"True"}'
        result = native.advisory_result(raw, "True")
        self.assertEqual(result["ProofStatus"], "unverified")
        for bad in ("", raw + "\n" + raw,
                    'info: STEPHARBOR_NATIVE {"Statement":"True","ProofStatus":"proved"}'):
            with self.assertRaises(ValueError):
                native.advisory_result(bad, "True")

    def test_candidate_replay_is_not_certification(self):
        candidate = {"Statement": "True", "Proof": "True.intro", "Axioms": []}
        raw = "info: STEPHARBOR_NATIVE_CHECK " + native.json.dumps(candidate)
        with patch.object(native, "execute", side_effect=[raw, raw]) as execute:
            result = native.attempt(IMAGE, "True", "prove", "simp")
            self.assertEqual(execute.call_count, 2)
            self.assertIn(b'"replay" "True.intro"', execute.call_args.args[1])
            self.assertEqual(result["ReplayStatus"], "matched")
            self.assertEqual(result["ProofStatus"], "unverified")
        changed = dict(candidate, Statement="False")
        with patch.object(native, "execute", side_effect=[
            raw, "info: STEPHARBOR_NATIVE_CHECK " + native.json.dumps(changed)
        ]):
            with self.assertRaisesRegex(ValueError, "mismatch"):
                native.attempt(IMAGE, "True", "prove", "simp")
        with self.assertRaisesRegex(ValueError, "unapproved"):
            native.proof_candidate("info: STEPHARBOR_NATIVE_CHECK " +
                                   native.json.dumps(dict(candidate, Axioms=["sorryAx"])))
        with self.assertRaises(ValueError):
            native.check_source("True", "prove", "search", "sorry")

    def test_no_host_fallback(self):
        with patch.object(native, "execute", side_effect=RuntimeError("no Docker")):
            with self.assertRaisesRegex(RuntimeError, "no Docker"):
                native.probe(IMAGE, "True")


@unittest.skipUnless(os.getenv("STEPHARBOR_NATIVE_LEAN_IMAGE"),
                     "requires operator-built Lean container")
class RealNativeLeanTest(unittest.TestCase):
    def test_real_mathlib_and_rejections(self):
        image = os.environ["STEPHARBOR_NATIVE_LEAN_IMAGE"]
        for statement in (
            "∀ n : ℕ, n + 0 = n",
            "∀ (G : Type) [AddCommGroup G] (H : AddSubgroup G), (0 : G) ∈ H",
            "∀ (f : ℕ → ℕ), Function.Injective f → Function.Injective f",
        ):
            self.assertEqual(native.probe(image, statement)["ProofStatus"], "unverified")
        for bad in ("Nat", "UnknownNativeConstant", "by sorry", 'True\n#check Nat'):
            with self.assertRaises((RuntimeError, ValueError)):
                native.probe(image, bad)

    def test_real_proof_and_refutation_replay(self):
        image = os.environ["STEPHARBOR_NATIVE_LEAN_IMAGE"]
        for statement, polarity, recipe in (
            ("∀ n : ℕ, n + 0 = n", "prove", "simp"),
            ("∀ (G : Type) [AddCommGroup G] (H : AddSubgroup G), (0 : G) ∈ H",
             "prove", "simp"),
            ("(1 : ℕ) = 0", "refute", "decide"),
        ):
            result = native.attempt(image, statement, polarity, recipe)
            self.assertEqual(result["ReplayStatus"], "matched")
            self.assertEqual(result["ProofStatus"], "unverified")
        with self.assertRaises((RuntimeError, ValueError)):
            native.attempt(image, "False", "prove", "simp")
        with self.assertRaises((RuntimeError, ValueError)):
            native.execute(image, native.check_source("False", "prove", "replay", "True.intro"))
        with self.assertRaises((RuntimeError, ValueError)):
            native.execute(image, native.check_source("False", "prove", "replay", "by sorry"))
        with self.assertRaises((RuntimeError, ValueError)):
            native.execute(image, native.check_source("True", "prove", "replay", "by native_decide"))


if __name__ == "__main__":
    unittest.main()
