import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import deploy


class DeployTest(unittest.TestCase):
    def test_profiles_and_arguments(self):
        with tempfile.TemporaryDirectory() as path:
            out = Path(path)
            a = deploy.arguments(["coverage", "ci", "--offline", "--resume"])
            env = {}
            with patch.object(deploy.shared, "prepare") as prepare:
                deploy.prepare(a, env)
                prepare.assert_called_once_with("offline", env)
            self.assertEqual(env[deploy.shared.MEMORY_ENV], "off")
            cmd = deploy.run_args(a, env, out)
            self.assertIn("-offline", cmd)
            self.assertIn("-resume", cmd)
            self.assertNotIn("-endpoint", cmd)
            a = deploy.arguments(["coverage", "online", "--jev", "--rank", "--polynomial-lean"])
            env = {deploy.shared.OLLAMA: "http://localhost:11434", deploy.shared.JEV: "http://localhost:8008"}
            with patch.object(deploy.shared, "prepare") as prepare, patch.object(deploy.shared, "prepare_lean") as lean:
                deploy.prepare(a, env)
                prepare.assert_called_once_with("jev", env)
                lean.assert_called_once_with(env, "research")
            cmd = deploy.run_args(a, env, out)
            self.assertIn("-rank", cmd)
            self.assertIn("-jev-url", cmd)
            self.assertIn("-lean-project", cmd)

    def test_optional_services_only_when_explicit(self):
        with tempfile.TemporaryDirectory() as path:
            output = Path(path)
            a = deploy.arguments(["coverage", "vector", "--vector-memory"])
            env = {deploy.shared.OLLAMA: "http://localhost:11434", deploy.shared.QDRANT: "http://localhost:6333"}
            with patch.object(deploy.shared, "prepare") as prepare:
                deploy.prepare(a, env)
                prepare.assert_called_once_with("online", env)
            self.assertEqual(env[deploy.shared.MEMORY_ENV], "required")
            self.assertIn("-vector-url", deploy.run_args(a, env, output))
            a = deploy.arguments(["fixed", "copilot", "--lean-copilot"])
            with patch.object(deploy.shared, "prepare") as prepare, patch.object(deploy, "EXAMPLE", output):
                with self.assertRaises(RuntimeError):
                    deploy.prepare(a, env)
                prepare.assert_called_once_with("online", env)
                project = output / "lean-copilot"
                project.mkdir()
                (project / "lake-manifest.json").write_text("{}")
                deploy.prepare(a, env)
                cmd = deploy.run_args(a, env, output)
                self.assertIn(project, cmd)
                self.assertIn("-lean-copilot", cmd)
                self.assertIn("-polynomial-lean", cmd)

    def test_research_stages_and_role_models(self):
        import json
        a = deploy.arguments(["research", "study", "--topic", "powers", "--plan-model", "planner", "--review-model", "critic", "--draft-model", "formalizer"])
        env = {deploy.shared.OLLAMA: "http://localhost:11434"}
        calls = []
        with tempfile.TemporaryDirectory() as path:
            out = Path(path)
            def publish(child, child_env, output):
                calls.append((child.mode, child.topic, deploy.shared.selected_model(child_env)))
                target = output / (child.id + ".json")
                payload = {"Values": {"r03-review": {"Text": "review guidance"}}} if child.mode == "explore" else {"State": {"Findings": [{"Candidate": {"Statement": "x + 1 = 1 + x"}, "Receipt": {"Status": "proved"}}]}}
                target.write_text(json.dumps(payload))
                if child.mode == "explore":
                    cmd = deploy.run_args(child, child_env, output)
                    self.assertIn("planner", cmd)
                    self.assertIn("critic", cmd)
                return target
            with patch.object(deploy, "publish", side_effect=publish):
                manifest = json.loads(deploy.research(a, env, out).read_text())
            self.assertEqual([c[0] for c in calls], ["explore", "discover", "draft"])
            self.assertNotIn("review guidance", calls[1][1])
            self.assertEqual(calls[2][2], "formalizer")
            self.assertNotIn("\n", calls[2][1])
            self.assertEqual(manifest["ProofStatus"], "unverified")
            self.assertEqual(manifest["Next"], "human-review")

    def test_research_optional_services_reach_discovery_only(self):
        import json
        a = deploy.arguments(["research", "full", "--topic", "powers", "--vector-memory", "--jev", "--lean-copilot", "--lean-session"])
        env = {deploy.shared.OLLAMA: "http://localhost:11434", deploy.shared.QDRANT: "http://localhost:6333", deploy.shared.JEV: "http://localhost:8008"}
        with tempfile.TemporaryDirectory() as path:
            out = Path(path)
            seen = []
            def publish(child, child_env, output):
                cmd = deploy.run_args(child, child_env, output)
                enabled = child.mode == "discover"
                for flag in ("-jev-url", "-vector-url", "-lean-copilot", "-lean-session"):
                    self.assertEqual(flag in cmd, enabled)
                self.assertNotIn("-polynomial-lean", cmd)
                seen.append(child.mode)
                target = output / (child.id + ".json")
                payload = {"Values": {"r03-review": {"Text": "review"}}} if child.mode == "explore" else {"State": {"Findings": [{"Candidate": {"Statement": "x + 1 = 1 + x"}, "Receipt": {"Status": "proved"}}]}}
                target.write_text(json.dumps(payload))
                return target
            with patch.object(deploy, "publish", side_effect=publish):
                deploy.research(a, env, out)
            self.assertEqual(seen, ["explore", "discover", "draft"])

    def test_research_ignores_narrative_and_skips_draft_without_proof(self):
        import json
        a = deploy.arguments(["research", "grounded", "--topic", "探索费马型方程", "--rounds", "1"])
        seen = []
        with tempfile.TemporaryDirectory() as path:
            out = Path(path)
            def publish(child, child_env, output):
                seen.append(child.mode)
                target = output / (child.id + ".json")
                if child.mode == "explore":
                    payload = {"Values": {"r01-review": {"Text": "INVENTED_TERM"}, "r01-experiment": {"Sweep": {"P": 2, "Q": 2, "R": 2, "Bound": 256, "Pairs": 65536, "Solutions": 2, "Primitive": 2, "Examples": [[3,4,5]]}}}}
                else:
                    self.assertIn("pairs=65536", child.topic)
                    self.assertNotIn("INVENTED_TERM", child.topic)
                    payload = {"State": {"Findings": []}}
                target.write_text(json.dumps(payload))
                return target
            with patch.object(deploy, "publish", side_effect=publish):
                result = json.loads(deploy.research(a, {}, out).read_text())
            self.assertEqual(seen, ["explore", "discover"])
            self.assertEqual(result["Next"], "no-proved-candidate")

    def test_parallel_configuration(self):
        a = deploy.arguments(["research", "parallel", "--topic", "powers", "--workers", "4", "--gpu-parallel", "2", "--lean-parallel", "3"])
        env = {deploy.shared.OLLAMA: "http://localhost:11434"}
        with patch.object(deploy.shared, "prepare"):
            deploy.prepare(a, env)
        self.assertEqual(env["OLLAMA_NUM_PARALLEL"], "2")
        a.mode = "discover"
        cmd = deploy.run_args(a, env, Path("."))
        for flag, value in (("-workers", "4"), ("-gpu-parallel", "2"), ("-lean-parallel", "3")):
            self.assertEqual(cmd[cmd.index(flag) + 1], value)

    def test_cloud_does_not_prepare_ollama(self):
        a = deploy.arguments(["explore", "cloud", "--topic", "groups", "--provider", "openai-compatible", "--endpoint", "https://example.com/v1/chat/completions", "--model", "model-id"])
        env = {"STEPHARBOR_LLM_API_KEY": "fixture-secret"}
        with patch.object(deploy.shared, "command"), patch.object(deploy.shared, "prepare") as prepare:
            deploy.prepare(a, env)
            prepare.assert_not_called()
        cmd = deploy.run_args(a, env, Path("."))
        self.assertEqual(cmd[cmd.index("-provider")+1], "openai-compatible")
        self.assertEqual(cmd[cmd.index("-endpoint")+1], a.endpoint)
        self.assertEqual(cmd[cmd.index("-model")+1], "model-id")
        self.assertNotIn("fixture-secret", cmd)

    def test_failed_checker_preserves_report(self):
        a = deploy.arguments(["fixed", "ci", "--offline"])
        with tempfile.TemporaryDirectory() as path:
            out = Path(path)
            target = out / "ci.json"
            target.write_text("previous")
            def execute(args, **kwargs):
                if kwargs.get("stdout"):
                    kwargs["stdout"].write(b"{}")
                else:
                    raise RuntimeError("bad report")
            with patch.object(deploy.shared, "execute", side_effect=execute), self.assertRaises(RuntimeError):
                deploy.publish(a, {}, out)
            self.assertEqual(target.read_text(), "previous")
            self.assertEqual(list(out.glob(".report.*")), [])


if __name__ == "__main__":
    unittest.main()
