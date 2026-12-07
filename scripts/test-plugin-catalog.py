"""Regression tests for catalog generation and exact staged checks."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().with_name("plugin_catalog.py")
ENTRY = {"description": "Example proof adapter", "status": "experimental",
         "capabilities": ["proof-check"], "keywords": ["证明"]}


class CatalogTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.git("init", "-q")
        self.write("plugins/fixture/adapter.go", "package fixture\n")
        self.write("plugins/fixture/README.md", "# Fixture\n")
        self.write("plugins/fixture/capability.json", json.dumps(ENTRY))
        self.write("plugins/fixture/sub/go.mod", "module fixture/sub\n")
        self.write("plugins/fixture/sub/main.go", "package main\n")
        self.write("plugins/fixture/sub/SKILL.md", "# Scoped instructions\n")
        self.run_catalog("--write")
        self.git("add", "--", "plugins")

    def git(self, *args):
        subprocess.run(["git", *args], cwd=self.root, check=True, capture_output=True)

    def write(self, name, content):
        p = self.root / name
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(content, encoding="utf-8")

    def run_catalog(self, *args, ok=True):
        result = subprocess.run([sys.executable, str(SCRIPT), *args], cwd=self.root,
                                capture_output=True, text=True)
        self.assertEqual(result.returncode == 0, ok, result.stdout + result.stderr)
        return result

    def test_discovery_and_determinism(self):
        self.run_catalog("--check")
        raw = (self.root / "plugins/catalog.json").read_bytes()
        plugin = json.loads(raw)["plugins"][0]
        self.assertEqual(plugin["packages"], ["plugins/fixture", "plugins/fixture/sub"])
        self.assertEqual(plugin["modules"], ["plugins/fixture/sub/go.mod"])
        self.assertIn("plugins/fixture/sub/SKILL.md", plugin["documentation"])
        self.assertEqual(len(json.loads(self.run_catalog("--find", "证明").stdout)), 1)
        self.assertEqual(json.loads(self.run_catalog("--find", "absent").stdout), [])
        self.run_catalog("--write")
        self.assertEqual((self.root / "plugins/catalog.json").read_bytes(), raw)

    def test_staged_metadata_and_docs(self):
        self.write("plugins/fixture/capability.json", "{}")
        self.run_catalog("--check")  # Unstaged changes do not affect the index.
        self.git("add", "--", "plugins/fixture/capability.json")
        self.run_catalog("--check", ok=False)
        self.write("plugins/fixture/capability.json", json.dumps(dict(ENTRY, status="active")))
        self.git("add", "--", "plugins/fixture/capability.json")
        self.run_catalog("--check", ok=False)
        self.run_catalog("--write")
        self.run_catalog("--check", ok=False)  # Generation never stages files.
        self.git("add", "--", "plugins/catalog.json")
        self.run_catalog("--check")
        self.git("rm", "--cached", "-f", "--", "plugins/fixture/README.md")
        self.run_catalog("--check", ok=False)

    def test_new_and_removed_plugins(self):
        self.write("plugins/new/new.go", "package new\n")
        self.git("add", "--", "plugins/new/new.go")
        self.run_catalog("--check", ok=False)
        self.run_catalog("--write", ok=False)
        self.git("rm", "-r", "-f", "--", "plugins/new", "plugins/fixture")
        self.run_catalog("--check", ok=False)
        self.run_catalog("--write")
        self.git("add", "--", "plugins/catalog.json")
        self.run_catalog("--check")
        self.assertEqual(json.loads((self.root / "plugins/catalog.json").read_bytes())["plugins"], [])

    def test_symlink_documentation_rejected(self):
        p = self.root / "plugins/fixture/README.md"
        p.unlink()
        p.symlink_to("capability.json")
        self.git("add", "--", "plugins/fixture/README.md")
        self.run_catalog("--check", ok=False)


if __name__ == "__main__":
    unittest.main()
