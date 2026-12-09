package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPinnedSkillIntegrity(t *testing.T) {
	m := fixture(t)
	for _, change := range []string{"none", "modified", "missing", "extra", "symlink", "deleted-tree"} {
		t.Run(change, func(t *testing.T) {
			root := t.TempDir()
			if err := installGuidance(root, m); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(root, filepath.FromSlash(skillPath))
			path := filepath.Join(dir, "SKILL.md")
			var err error
			switch change {
			case "modified":
				err = os.WriteFile(path, []byte("changed"), 0644)
			case "missing":
				err = os.Remove(path)
			case "extra":
				err = os.WriteFile(filepath.Join(dir, "extra.md"), []byte("extra"), 0644)
			case "symlink":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(m.Dir, filepath.FromSlash(skillPath), "SKILL.md"), path); err != nil {
					t.Skip(err)
				}
			case "deleted-tree":
				err = os.RemoveAll(dir)
			}
			if err != nil {
				t.Fatal(err)
			}
			if expected, err := skillExpected(root); err != nil || !expected {
				t.Fatal("installed navigation not recognized", err)
			}
			if err := verifyInstalledSkill(root, m); (err == nil) != (change == "none") {
				t.Fatalf("%s: %v", change, err)
			}
		})
	}
	if expected, err := skillExpected(t.TempDir()); err != nil || expected {
		t.Fatal("library-only project unexpectedly requires Skill", err)
	}
}
