import unittest

from upgrade_impact import classify


class UpgradeImpactTest(unittest.TestCase):
    def test_root_facade(self):
        self.assertEqual(classify("app.go"), [
            "persistence_review", "public_api_review", "runtime_behavior_review",
        ])

    def test_storage(self):
        self.assertIn("persistence_review", classify("plugins/storage/sqlite/storage.go"))

    def test_test_does_not_imply_public_api(self):
        self.assertEqual(classify("src/queue/queue_test.go"), ["test_review"])

    def test_nested_module_and_skill(self):
        self.assertIn("dependencies", classify("plugins/mcp/go.mod"))
        self.assertIn("security_release_review", classify(".agents/skills/stepharbor/SKILL.md"))
        self.assertIn("agent_cli_review", classify(".agents/skills/stepharbor/SKILL.md"))

    def test_unknown_not_dropped(self):
        self.assertEqual(classify("unknown.data"), ["other"])


if __name__ == "__main__":
    unittest.main()
