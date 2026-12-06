import unittest
from unittest.mock import patch

import bootstrap


class BootstrapTest(unittest.TestCase):
    def test_explicit_address_wins(self):
        self.assertEqual(
            bootstrap.service_candidates({bootstrap.OLLAMA: "http://localhost:1234/"}, bootstrap.OLLAMA, 11434, "172.20.0.1"),
            ["http://localhost:1234"],
        )

    def test_wsl_candidates(self):
        self.assertEqual(
            bootstrap.service_candidates({}, bootstrap.OLLAMA, 11434, "172.20.0.1"),
            ["http://127.0.0.1:11434", "http://172.20.0.1:11434"],
        )

    def test_windows_exe_preferred_and_env_forwarded(self):
        with patch.object(bootstrap, "WSL", True), patch.object(
                bootstrap.shutil, "which", side_effect=lambda name: "/bin/" + name):
            binary = bootstrap.ollama_command()
            self.assertEqual(binary, "/bin/ollama.exe")
            env = bootstrap.ollama_env({"WSLENV": "TEST/u:OLLAMA_HOST/u"}, "http://172.20.0.1:11434", binary)
        self.assertEqual(env["OLLAMA_HOST"], "http://172.20.0.1:11434")
        self.assertIn("OLLAMA_HOST/w", env["WSLENV"])
        self.assertIn("TEST/u", env["WSLENV"])

    def test_offline_never_prepares_services(self):
        with patch.object(bootstrap, "command"), patch.object(
                bootstrap, "prepare_ollama") as ollama, patch.object(
                bootstrap, "prepare_qdrant") as qdrant:
            bootstrap.prepare("offline", {})
            ollama.assert_not_called()
            qdrant.assert_not_called()

    def test_skip_installed_models(self):
        models = {bootstrap.model_name(bootstrap.DEFAULT_MODEL), bootstrap.model_name(bootstrap.EMBEDDING_MODEL)}
        env = {}
        with patch.object(bootstrap, "first_ready", return_value="http://127.0.0.1:11434"), \
                patch.object(bootstrap, "ollama_command", return_value="ollama.exe"), \
                patch.object(bootstrap, "installed_models", return_value=models), \
                patch.object(bootstrap, "pull_model") as pull:
            bootstrap.prepare_ollama(env, None)
            pull.assert_not_called()
        self.assertEqual(env[bootstrap.OLLAMA], "http://127.0.0.1:11434")
        self.assertEqual(env[bootstrap.MEMORY_ENV], "required")

    def test_only_one_model_download(self):
        env = {}
        with patch.object(bootstrap, "first_ready", return_value="http://127.0.0.1:11434"), \
                patch.object(bootstrap, "ollama_command", return_value="ollama.exe"), \
                patch.object(bootstrap, "installed_models", side_effect=[set(), {bootstrap.model_name(bootstrap.DEFAULT_MODEL)}]), \
                patch.object(bootstrap, "pull_model") as pull:
            bootstrap.prepare_ollama(env, None)
            pull.assert_called_once_with("http://127.0.0.1:11434", "ollama.exe", env, bootstrap.DEFAULT_MODEL)
        self.assertEqual(env[bootstrap.MEMORY_ENV], "off")
        args = bootstrap.run_args("online", "abc", False, env)
        self.assertNotIn("-shared-memory", args)
        self.assertEqual(args[args.index("-model") + 1], args[args.index("-decision-model") + 1])

    def test_discovery_args(self):
        args = bootstrap.run_args("discover", "d", True, {}, topic="integer identities", rounds=2)
        self.assertIn("-discover-topic", args)
        self.assertIn("-lean-project", args)
        self.assertIn("-resume", args)
        offline = bootstrap.run_args("discover-offline", "d", False, {}, topic="integer identities")
        self.assertIn("-offline", offline)
        self.assertNotIn("-lean-project", offline)

    def test_formalization_args(self):
        args = bootstrap.run_args("research", "draft", False, {}, topic="Fermat Last Theorem")
        self.assertIn("-formalize-topic", args)
        self.assertNotIn("-lean-project", args)
        self.assertNotIn("-theorem-file", args)
        self.assertNotIn("-shared-memory", args)

    def test_resume_args(self):
        args = bootstrap.run_args("copilot", "abc", True, {bootstrap.MEMORY_ENV: "required"})
        self.assertIn("-resume", args)
        self.assertIn("-lean-search", args)
        self.assertIn("-shared-memory", args)


if __name__ == "__main__":
    unittest.main()
