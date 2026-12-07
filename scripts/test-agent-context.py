"""Test repository context injection without requiring a live Codex session."""
import hashlib
import importlib.util
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
SCRIPT = ROOT / "scripts/agent-context.py"
spec = importlib.util.spec_from_file_location("agent_context", SCRIPT)
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class AgentContextTest(unittest.TestCase):
    def test_config_and_current_documents(self):
        config = json.loads((ROOT / ".codex/hooks.json").read_text())
        self.assertEqual(set(config["hooks"]), module.EVENTS)
        for event, groups in config["hooks"].items():
            for group in groups:
                for command in group["hooks"]:
                    self.assertEqual(command["type"], "command")
                    self.assertIn("scripts/agent-context.py", command["command"])
            proc = subprocess.run(
                [sys.executable, str(SCRIPT), "--hook"],
                input=json.dumps({"hook_event_name": event, "prompt": "PRIVATE_PROMPT"}),
                text=True, capture_output=True, check=True,
                cwd=ROOT / "skills",
            )
            output = json.loads(proc.stdout)["hookSpecificOutput"]
            self.assertEqual(output["hookEventName"], event)
            text = output["additionalContext"]
            self.assertNotIn("PRIVATE_PROMPT", text)
            self.assertIn("src/capabilities.json", text)
            self.assertIn("scripts/plugin_catalog.py --find", text)
            self.assertNotIn((ROOT / "src/capabilities.json").read_text(), text)
            self.assertIn("plugins/catalog.json", text)
            self.assertIn("Mathematical research: native library first", text)
            self.assertIn("Responsibility-first architecture (mandatory)", text)
            self.assertIn("Responsibility and dependency review", text)
            self.assertIn("Architecture acceptance before implementation", text)
            self.assertIn("Contract and data-flow review", text)
            self.assertIn("First-use usability (mandatory)", text)
            self.assertIn("First-use API acceptance", text)
            self.assertIn("Autonomous review-fix loop (maximum three rounds)", text)
            self.assertIn("verify every finding", text)
            self.assertIn("No human approval during development", text)
            self.assertIn("references/math-research.md", text)
            self.assertNotIn((ROOT / "skills/stepharbor/references/math-research.md").read_text(), text)
            self.assertNotIn((ROOT / "skills/stepharbor/references/operator.md").read_text(), text)
            self.assertNotIn((ROOT / "plugins/catalog.json").read_text(), text)
            parts = []
            for name in module.DOCUMENTS:
                content = (ROOT / name).read_bytes().decode("utf-8")
                self.assertIn(content, text)
                parts.append(f"## Repository file: {name}\n\n{content}")
            self.assertIn(hashlib.sha256("\n\n".join(parts).encode()).hexdigest(), text)

    def test_missing_policy_and_refresh(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            for name in module.DOCUMENTS:
                path = root / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(f"policy {name}", encoding="utf-8")
            old = module.context(root)
            (root / "AGENTS.md").write_text("updated policy", encoding="utf-8")
            self.assertNotEqual(old, module.context(root))
            (root / "AGENTS.md").unlink()
            self.assertEqual(module.hook("UserPromptSubmit", root)["decision"], "block")
            self.assertFalse(module.hook("SessionStart", root)["continue"])
            sub = module.hook("SubagentStart", root)["hookSpecificOutput"]
            self.assertIn("Do not edit or publish", sub["additionalContext"])

    def test_manual_preflight(self):
        result = subprocess.run(
            [sys.executable, str(SCRIPT)], capture_output=True, text=True, check=True,
        )
        self.assertIn("Policy SHA-256:", result.stdout)


if __name__ == "__main__":
    unittest.main()
