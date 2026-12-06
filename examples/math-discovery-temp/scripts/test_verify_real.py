import hashlib
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

import verify_real as gate


class RealGateTest(unittest.TestCase):
    def test_axiom_allowlist(self):
        self.assertTrue(gate.axiom_receipt("'research_goal' does not depend on any axioms"))
        self.assertTrue(gate.axiom_receipt("'research_goal' depends on axioms: [propext, Quot.sound]"))
        for output in ("", "'research_goal' depends on axioms: [sorryAx]", "'other' does not depend on any axioms"):
            self.assertFalse(gate.axiom_receipt(output))

    def test_replay_rejects_bad_hash_and_axioms(self):
        source = "#print axioms research_goal\n"
        receipt = {"Source": source, "SourceSHA256": "bad"}
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp)
            with patch.object(gate.subprocess, "run") as run, self.assertRaises(RuntimeError):
                gate.replay(receipt, path, "lake", {}, path, "bad-hash")
                run.assert_not_called()
            receipt["SourceSHA256"] = hashlib.sha256(source.encode()).hexdigest()
            with patch.object(gate.subprocess, "run", return_value=SimpleNamespace(returncode=0, stdout="'research_goal' depends on axioms: [sorryAx]")), self.assertRaises(RuntimeError):
                gate.replay(receipt, path, "lake", {}, path, "bad-axioms")

    def test_missing_backend_fails_gate(self):
        with tempfile.TemporaryDirectory() as tmp:
            output = Path(tmp) / "fresh"
            with patch.object(gate, "installed_environment", side_effect=RuntimeError("missing backend")):
                self.assertEqual(gate.main(["--output", str(output)]), 1)
            self.assertIn('"status": "failed"', (output / "acceptance.json").read_text())
            self.assertNotIn('"status": "passed"', (output / "acceptance.json").read_text())


if __name__ == "__main__":
    unittest.main()
