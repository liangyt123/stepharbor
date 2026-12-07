import argparse
import contextlib
import io
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch, MagicMock

import deploy
import deploy_mcp as mcp


class MCPDeploymentTest(unittest.TestCase):
    def test_entrypoint(self):
        with patch.object(mcp, "main", return_value=0) as run:
            self.assertEqual(deploy.main(["mcp", "--client", "doubao"]), 0)
            run.assert_called_once_with(["--client", "doubao"])

    def test_argument_guards(self):
        for args in (["--hostname", "example.com"], ["--port", "8787"],
                     ["--math-compute-only"], ["--id", "../escape"],
                     ["--native-lean-image", "latest"],
                     ["--native-lean-image", "sha256:" + "a" * 64, "--sage", "--math-compute-only"],
                     ["--tunnel", "not-uuid", "--hostname", "example.com"]):
            with self.subTest(args=args), self.assertRaises(SystemExit):
                mcp.arguments(args)
        a = mcp.arguments(["--sage", "--math-compute-only"])
        cmd = mcp.service_args(a, Path("/bin/math"), Path("/state"))
        self.assertIn("-math-compute-only", cmd)
        self.assertIn("-sage", cmd)
        self.assertNotIn("-endpoint", cmd)

    def test_prepared_project_and_warm_session(self):
        with tempfile.TemporaryDirectory() as folder:
            a = mcp.arguments(["--lean-project", folder, "--lean-session", "--lean-parallel", "1"])
            cmd = mcp.service_args(a, Path("/bin/math"), Path("/state"))
            self.assertEqual(cmd[cmd.index("-lean-project") + 1], str(Path(folder).resolve()))
            self.assertIn("-lean-session", cmd)
            self.assertEqual(cmd[cmd.index("-lean-parallel") + 1], "1")
        with self.assertRaises(SystemExit):
            mcp.arguments(["--sage", "--math-compute-only", "--lean-session"])

    @unittest.skipUnless(os.name == "posix", "private POSIX token files")
    def test_token_persistence_and_permissions(self):
        with tempfile.TemporaryDirectory() as path:
            p = Path(path) / "remote.token"
            token = mcp.load_token(p)
            self.assertEqual(len(token), 64)
            self.assertEqual(token, mcp.load_token(p))
            self.assertEqual(p.stat().st_mode & 0o777, 0o600)
            other = Path(path) / "internal.token"
            self.assertNotEqual(token, mcp.load_token(other))
            p.chmod(0o644)
            with self.assertRaises(ValueError):
                mcp.load_token(p)

    def test_stop_reverse_order(self):
        order = []
        children = []
        for name in ("math", "bridge", "tunnel"):
            child = MagicMock()
            child.poll.return_value = None
            child.terminate.side_effect = lambda name=name: order.append(name)
            children.append((name, child))
        mcp.stop(children)
        self.assertEqual(order, ["tunnel", "bridge", "math"])

    def test_readiness_rejects_exited_child(self):
        child = MagicMock()
        child.poll.return_value = 1
        child.returncode = 1
        probe = MagicMock()
        with self.assertRaisesRegex(RuntimeError, "exited"):
            mcp.wait_for(probe, [("bridge", child)])
        probe.assert_not_called()

    def test_math_validation_checks(self):
        checks = mcp.validation_checks(mcp.arguments([]))
        self.assertEqual({args["capability"] for _, args in checks},
                         {"math-formalize", "math-prove", "math-refute", "math-memory", "math-research"})
        compute = mcp.validation_checks(mcp.arguments(["--sage", "--math-compute-only"]))
        self.assertEqual({args["capability"] for _, args in compute}, {"math-compute", "math-research"})

    def test_proof_checks(self):
        proofs = mcp.proof_checks(mcp.arguments([]))
        self.assertEqual([p[2] for p in proofs], ["proved", "refuted"])
        self.assertEqual(proofs[0][1]["Equality"]["Domain"], "ZMod")
        self.assertEqual(mcp.native_checks(mcp.arguments([])), [])
        native_args = mcp.arguments(["--native-lean-image", "sha256:" + "a" * 64])
        native = mcp.native_checks(native_args)
        self.assertEqual([p[2] for p in native], ["unverified"] * 3)
        self.assertTrue(all(isinstance(p[1]["Proposition"], str) for p in native))
        self.assertTrue(any(tool == "validate_graph" and args["nodes"][0]["id"] == "native"
                            for tool, args in mcp.validation_checks(native_args)))
        self.assertEqual(mcp.proof_checks(mcp.arguments(["--sage", "--math-compute-only"])), [])

    def test_native_rejects_tunnel(self):
        with self.assertRaises(SystemExit):
            mcp.arguments(["--native-lean-image", "sha256:" + "a" * 64,
                           "--tunnel", "00000000-0000-0000-0000-000000000001", "--hostname", "mcp.example.com"])

    @unittest.skipUnless(os.name == "posix", "POSIX deployment")
    def test_proof_health_does_not_stop_resident_service(self):
        for outcome in ("unknown", "passed", "protocol", "child_exit", "native", "auth"):
            with self.subTest(outcome=outcome), tempfile.TemporaryDirectory() as folder:
                a = mcp.arguments(["--state-dir", folder] +
                                  (["--native-lean-image", "sha256:" + "a" * 64]
                                   if outcome == "native" else []))
                children = [MagicMock(), MagicMock()]
                for child in children:
                    child.poll.return_value = None
                stdout, stderr = io.StringIO(), io.StringIO()
                sleeps = []
                def probe(port, token, **kwargs):
                    if kwargs.get("validations") and outcome == "auth":
                        raise RuntimeError("authentication failed")
                    if kwargs.get("native_checks"):
                        raise ValueError("native advisory smoke mismatch")
                    if kwargs.get("proof_checks"):
                        self.assertEqual(json.loads(stdout.getvalue())["proof_execution"], "pending")
                        self.assertEqual(json.loads(stdout.getvalue())["url"], "http://127.0.0.1:8790/mcp")
                        for child in children:
                            child.terminate.assert_not_called()
                        if outcome == "protocol":
                            raise ValueError("MCP tool response invalid")
                        if outcome == "child_exit":
                            children[0].poll.return_value = 1
                            children[0].returncode = 1
                        if outcome in ("unknown", "child_exit"):
                            raise mcp.cloudflare.ProofSmokeError("proof not certified")
                def sleep(seconds):
                    sleeps.append(seconds)
                    for child in children:
                        child.terminate.assert_not_called()
                    raise KeyboardInterrupt
                previous_umask = os.umask(0o077)
                try:
                    with patch.object(mcp.shared, "command"), patch.object(mcp.shared, "execute"), \
                         patch.object(mcp, "assert_available"), patch.object(mcp.shutil, "which", return_value="/bin/lake"), \
                         patch.object(mcp, "EXAMPLE", MagicMock()), \
                         patch.object(mcp.subprocess, "Popen", side_effect=children), \
                         patch.object(mcp.cloudflare, "probe", side_effect=probe), \
                         patch.object(mcp.time, "sleep", side_effect=sleep), \
                         contextlib.redirect_stdout(stdout), contextlib.redirect_stderr(stderr):
                        if outcome in ("unknown", "passed"):
                            with self.assertRaises(KeyboardInterrupt):
                                mcp.run(a)
                        elif outcome in ("protocol", "native"):
                            with self.assertRaises(ValueError):
                                mcp.run(a)
                        else:
                            with self.assertRaises(RuntimeError):
                                mcp.run(a)
                    if outcome in ("unknown", "passed"):
                        self.assertEqual(sleeps, [1])
                        self.assertIn("Lean proof health: " + ("degraded" if outcome == "unknown" else "passed"),
                                      stderr.getvalue())
                    else:
                        self.assertEqual(sleeps, [])
                    if outcome in ("native", "auth"):
                        self.assertEqual(stdout.getvalue(), "")
                    for child in children[1:] if outcome == "child_exit" else children:
                        child.terminate.assert_called_once()
                finally:
                    os.umask(previous_umask)

    def test_probe_actual_capability_and_public_tls(self):
        def response(status, payload):
            import json
            result = MagicMock()
            result.status = status
            result.read.return_value = json.dumps(payload).encode()
            return result
        def replies(name):
            return [
                response(401, {}),
                response(200, {"result": {"protocolVersion": "2025-11-25"}}),
                response(202, {}),
                response(200, {"result": {"tools": [{"name": x} for x in
                    ("list_workflows", "describe_workflow", "submit_run")]}}),
                response(200, {"result": {"isError": False,
                    "structuredContent": {"data": [{"name": name}]}}}),
            ]
        with patch.object(mcp.cloudflare.http.client, "HTTPSConnection") as dial:
            conn = dial.return_value
            conn.getresponse.side_effect = replies("math-research")
            mcp.cloudflare.probe(443, "a" * 64, hostname="mcp.example.com",
                                 capabilities=["math-research"])
            dial.assert_called_with("mcp.example.com", 443, timeout=5)
            validation = [("validate_graph", {"capability": "math-research", "nodes": []})]
            conn.getresponse.side_effect = replies("math-research") + [
                response(200, {"result": {"structuredContent": {"data": {"valid": True}}}})]
            mcp.cloudflare.probe(443, "a" * 64, hostname="mcp.example.com",
                                 capabilities=["math-research"], validations=validation)
            conn.getresponse.side_effect = replies("math-research") + [
                response(200, {"result": {"isError": True, "structuredContent": {
                    "error": {"code": "invalid_input", "message": "bad node"}}}})]
            with self.assertRaisesRegex(ValueError, "typed validation failed"):
                mcp.cloudflare.probe(443, "a" * 64, hostname="mcp.example.com",
                                     capabilities=["math-research"], validations=validation)
            proof = [("math-prove", {"Path": "intro/simp"}, "proved")]
            conn.getresponse.side_effect = replies("math-research") + [
                response(200, {"result": {"structuredContent": {"data": {"accepted": True}}}}),
                response(200, {"result": {"structuredContent": {"data": {"value": {
                    "ProofStatus": "proved", "Proof": {"Status": "proved"}}}}}})]
            mcp.cloudflare.probe(443, "a" * 64, hostname="mcp.example.com",
                                 capabilities=["math-research"], proof_checks=proof)
            conn.getresponse.side_effect = replies("math-research") + [
                response(200, {"result": {"structuredContent": {"data": {"accepted": True}}}}),
                response(200, {"result": {"structuredContent": {"data": {"value": {
                    "ProofStatus": "proved", "Proof": {"Status": "unproved"}}}}}})]
            with self.assertRaisesRegex(ValueError, "did not certify") as err:
                mcp.cloudflare.probe(443, "a" * 64, hostname="mcp.example.com",
                                     capabilities=["math-research"], proof_checks=proof)
            self.assertNotIsInstance(err.exception, mcp.cloudflare.ProofSmokeError)
            conn.getresponse.side_effect = replies("math-research") + [
                response(200, {"result": {"structuredContent": {"data": {"accepted": True}}}}),
                response(200, {"result": {"structuredContent": {"data": {"value": {
                    "ProofStatus": "unknown", "Proof": {"Status": "unproved",
                    "Diagnostic": "context deadline exceeded; PRIVATE_DIAGNOSTIC"}}}}}})]
            with self.assertRaisesRegex(mcp.cloudflare.ProofSmokeError, "cause=context deadline exceeded") as err:
                mcp.cloudflare.probe(443, "a" * 64, hostname="mcp.example.com",
                                     capabilities=["math-research"], proof_checks=proof)
            self.assertNotIn("PRIVATE_DIAGNOSTIC", str(err.exception))
            # A cold Lean import may take longer than the previous 90s
            # deployment deadline. No actual sleep is needed for this check.
            accepted = response(200, {"result": {"structuredContent": {"data": {"accepted": True}}}})
            certified = response(200, {"result": {"structuredContent": {"data": {"value": {
                "ProofStatus": "proved", "Proof": {"Status": "proved"}}}}}})
            conn.getresponse.side_effect = replies("math-research") + [accepted, certified]
            with patch.object(mcp.cloudflare.time, "monotonic", side_effect=[0, 91]):
                mcp.cloudflare.probe(443, "a" * 64, hostname="mcp.example.com",
                                     capabilities=["math-research"], proof_checks=proof)

            failure = response(200, {"result": {"isError": True, "structuredContent": {
                "error": {"code": "job_failed", "message": "inspect status"}}}})
            failed_status = response(200, {"result": {"structuredContent": {"data": {"job": {
                "State": "failed", "Attempt": 3,
                "LastError": "context deadline exceeded; PRIVATE_DIAGNOSTIC"}}}}})
            conn.getresponse.side_effect = replies("math-research") + [accepted, failure, failed_status]
            with self.assertRaisesRegex(mcp.cloudflare.ProofSmokeError, "fault=job_failed; state=failed; attempt=3; cause=context deadline exceeded") as err:
                mcp.cloudflare.probe(443, "a" * 64, hostname="mcp.example.com",
                                     capabilities=["math-research"], proof_checks=proof)
            self.assertNotIn("PRIVATE_DIAGNOSTIC", str(err.exception))

            conn.getresponse.side_effect = replies("math-research") + [accepted, failed_status]
            with patch.object(mcp.cloudflare.time, "monotonic", side_effect=[0, 301]):
                with self.assertRaisesRegex(mcp.cloudflare.ProofSmokeError, "timed out.*state=failed"):
                    mcp.cloudflare.probe(443, "a" * 64, hostname="mcp.example.com",
                                         capabilities=["math-research"], proof_checks=proof)

            conn.getresponse.side_effect = replies("math-research") + [accepted, failure, OSError("PRIVATE_TRANSPORT")]
            with self.assertRaisesRegex(mcp.cloudflare.ProofSmokeError, "execution failed.*status unavailable") as err:
                mcp.cloudflare.probe(443, "a" * 64, hostname="mcp.example.com",
                                     capabilities=["math-research"], proof_checks=proof)
            self.assertNotIn("PRIVATE_TRANSPORT", str(err.exception))
            conn.getresponse.side_effect = replies("sum")
            with self.assertRaisesRegex(ValueError, "capability discovery"):
                mcp.cloudflare.probe(443, "a" * 64, hostname="mcp.example.com",
                                     capabilities=["math-research"])


if __name__ == "__main__":
    unittest.main()
