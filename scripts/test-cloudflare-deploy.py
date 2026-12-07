"""Exercise the config and preflight without account credentials or network access."""
import argparse
import importlib.util
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

SPEC = importlib.util.spec_from_file_location("deploy_cloudflare", Path(__file__).with_name("deploy-cloudflare.py"))
deploy = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(deploy)
ID = "12345678-1234-4234-8234-123456789abc"


class DeploymentTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        root = Path(temp.name)
        self.creds = root / "credential.json"
        self.creds.write_text(json.dumps({"TunnelID": ID, "TunnelSecret": "fixture", "AccountTag": "fixture"}))
        self.creds.chmod(0o600)
        self.args = argparse.Namespace(tunnel=ID, hostname="mcp.example.com", credentials=str(self.creds),
                                       port=8790, config_dir=str(root / "config"))

    def test_config_and_idempotence(self):
        _, _, path = deploy.configure(self.args)
        value = json.loads(path.read_bytes())
        self.assertEqual(value["ingress"], [
            {"hostname": "mcp.example.com", "path": "^/mcp$", "service": "http://127.0.0.1:8790",
             "originRequest": {"httpHostHeader": "127.0.0.1:8790"}},
            {"service": "http_status:404"}])
        self.assertNotIn("fixture", path.read_text())
        self.assertEqual(path.stat().st_mode & 0o777, 0o600)
        self.assertEqual(deploy.configure(self.args)[2], path)
        self.args.port = 8791
        with self.assertRaisesRegex(ValueError, "refusing to overwrite"):
            deploy.configure(self.args)

    def test_reject_invalid_inputs(self):
        for host in ("*.example.com", "https://mcp.example.com", "x.example.com/mcp", "localhost"):
            self.args.hostname = host
            with self.assertRaises(ValueError):
                deploy.configure(self.args)
        self.args.hostname = "mcp.example.com"
        self.creds.chmod(0o644)
        with self.assertRaisesRegex(ValueError, "private"):
            deploy.configure(self.args)
        self.creds.chmod(0o600)
        self.args.tunnel = "22345678-1234-4234-8234-123456789abc"
        with self.assertRaisesRegex(ValueError, "does not match"):
            deploy.configure(self.args)

    def test_probe_fails_closed_and_discovery(self):
        from unittest.mock import MagicMock
        def response(status, data):
            r = MagicMock()
            r.status = status
            r.read.return_value = json.dumps(data).encode()
            return r
        token = "a" * 32
        with patch.object(deploy.http.client, "HTTPConnection") as dial:
            conn = dial.return_value
            conn.getresponse.return_value = response(200, {})
            with self.assertRaisesRegex(ValueError, "unauthenticated"):
                deploy.probe(8790, token)
            conn.reset_mock()
            conn.getresponse.side_effect = [
                response(401, {}),
                response(200, {"result": {"protocolVersion": "2025-11-25"}}),
                response(202, {}),
                response(200, {"result": {"tools": [{"name": name} for name in
                    ("list_workflows", "describe_workflow", "submit_run")]}}),
            ]
            deploy.probe(8790, token)
            calls = conn.request.call_args_list
            self.assertNotIn("Authorization", calls[0].args[3])
            for call in calls[1:]:
                self.assertEqual(call.args[3]["Authorization"], "Bearer " + token)
            self.assertEqual(calls[-1].args[3]["MCP-Protocol-Version"], "2025-11-25")


if __name__ == "__main__":
    unittest.main()
