import os
import subprocess
import tempfile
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
        args = native.command(IMAGE, "stepharbor-native-" + "b" * 32, "/isolated/config")
        self.assertEqual(args[args.index("--config") + 1], "/isolated/config")
        self.assertEqual(args[args.index("--log-driver") + 1], "none")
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
                native.command(bad, "stepharbor-native-" + "b" * 32, "/isolated/config")

    def test_client_does_not_inherit_secrets(self):
        with patch.dict(os.environ, {"HTTP_PROXY": "private", "DOCKER_CONFIG": "/private",
                                     "DOCKER_HOST": "remote", "API_TOKEN": "private"}):
            env = native.client_environment()
            self.assertEqual(set(env), {"PATH", "LANG"})
            self.assertNotIn("private", repr(env))

    def test_advisory_not_proof(self):
        raw = 'STEPHARBOR_NATIVE {"Statement":"True"}'
        result = native.advisory_result("other informational message\n" + raw + "\n", "True")
        self.assertEqual(result["ProofStatus"], "unverified")
        for bad in ("", raw + "\n" + raw,
                    "Probe.lean:1:1: error: " + raw,
                    "unrelated " + raw,
                    "STEPHARBOR_NATIVE_CHECK " + native.json.dumps({"Statement": "True"}),
                    'STEPHARBOR_NATIVE {"Statement":"True","ProofStatus":"proved"}',
                    "STEPHARBOR_NATIVE {not-json}"):
            with self.assertRaises(ValueError):
                native.advisory_result(bad, "True")

    def test_candidate_replay_is_not_certification(self):
        candidate = {"Statement": "True", "Proof": "True.intro", "Axioms": []}
        raw = "STEPHARBOR_NATIVE_CHECK " + native.json.dumps(candidate)
        with patch.object(native, "execute", side_effect=[raw, raw]) as execute:
            result = native.attempt(IMAGE, "True", "prove", "simp")
            self.assertEqual(execute.call_count, 2)
            self.assertIn(b'"replay" "True.intro"', execute.call_args.args[1])
            self.assertEqual(result["ReplayStatus"], "matched")
            self.assertEqual(result["ProofStatus"], "unverified")
        changed = dict(candidate, Statement="False")
        with patch.object(native, "execute", side_effect=[
            raw, "STEPHARBOR_NATIVE_CHECK " + native.json.dumps(changed)
        ]):
            with self.assertRaisesRegex(ValueError, "mismatch"):
                native.attempt(IMAGE, "True", "prove", "simp")
        with self.assertRaisesRegex(ValueError, "unapproved"):
            native.proof_candidate("STEPHARBOR_NATIVE_CHECK " +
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
    def test_real_container_boundary(self):
        image = os.environ["STEPHARBOR_NATIVE_LEAN_IMAGE"]
        name = "stepharbor-native-" + "c" * 32
        with tempfile.TemporaryDirectory() as config:
            args = native.command(image, name, config)
            # Fixed test fixture only; never expose shell input to the agent.
            args[-1] = (
                'test "$(id -u)" = 65534; '
                'grep -Eq "^NoNewPrivs:[[:space:]]+1$" /proc/self/status; '
                'grep -Eq "^CapEff:[[:space:]]+0+$" /proc/self/status; '
                'test ! -S /var/run/docker.sock; '
                'test -z "$(env | grep -iE "^(https?_proxy|all_proxy|API_TOKEN)=" || true)"; '
                'test ! -w /opt/math; '
                'test "$(wc -l < /proc/net/route)" -eq 1; '
                'test -w /tmp'
            )
            try:
                proc = subprocess.run(args, input=b"", capture_output=True,
                                      env=native.client_environment(), timeout=90)
                self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
            finally:
                subprocess.run(native.docker_client(config) + ["rm", "-f", name],
                               stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                               env=native.client_environment(), timeout=15, check=True)

    def assert_lean_rejected(self, image, source):
        # A missing image, timeout, output decoding error or sandbox failure
        # is NOT evidence that Lean rejected the mathematical input.
        with self.assertRaisesRegex(
            RuntimeError, r"(?s)isolated Lean exit 1: .*Probe\.lean:\d+:\d+: error(?:\([^)]+\))?:"
        ):
            native.execute(image, source)

    def test_real_mathlib_and_rejections(self):
        image = os.environ["STEPHARBOR_NATIVE_LEAN_IMAGE"]
        for statement in (
            "∀ n : ℕ, n + 0 = n",
            "∀ (G : Type) [AddCommGroup G] (H : AddSubgroup G), (0 : G) ∈ H",
            "∀ (f : ℕ → ℕ), Function.Injective f → Function.Injective f",
            "∀ (F : Type) [Field F] [DecidableEq F] (W : WeierstrassCurve F)"
            " (P : WeierstrassCurve.Affine.Point (WeierstrassCurve.toAffine W)), P + 0 = P",
        ):
            with self.subTest(statement=statement):
                self.assertEqual(native.probe(image, statement)["ProofStatus"], "unverified")
        for bad in ("Nat", "UnknownNativeConstant", "by sorry", 'True\n#check Nat'):
            with self.subTest(rejected=bad):
                self.assert_lean_rejected(image, native.source_for(bad))

    def test_real_proof_and_refutation_replay(self):
        image = os.environ["STEPHARBOR_NATIVE_LEAN_IMAGE"]
        for statement, polarity, recipe in (
            ("∀ n : ℕ, n + 0 = n", "prove", "simp"),
            ("∀ (G : Type) [AddCommGroup G] (H : AddSubgroup G), (0 : G) ∈ H",
             "prove", "simp"),
            ("(1 : ℕ) = 0", "refute", "decide"),
        ):
            with self.subTest(statement=statement, polarity=polarity):
                result = native.attempt(image, statement, polarity, recipe)
                self.assertEqual(result["ReplayStatus"], "matched")
                self.assertEqual(result["ProofStatus"], "unverified")
        for statement, mode, data in (
            ("False", "search", "simp"),
            ("False", "replay", "True.intro"),
            ("False", "replay", "by sorry"),
            ("True", "replay", "by native_decide"),
        ):
            with self.subTest(rejected=data, statement=statement):
                self.assert_lean_rejected(
                    image, native.check_source(statement, "prove", mode, data))


if __name__ == "__main__":
    unittest.main()
