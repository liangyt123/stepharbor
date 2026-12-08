package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSkillSyncAndRollback(t *testing.T) {
	old, next := fixture(t), fixture(t)
	next.Version = "v0.2.0"
	write := func(path, value string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(next.Dir, filepath.FromSlash(skillPath), "SKILL.md"), "new skill\n")
	write(filepath.Join(next.Dir, filepath.FromSlash(skillPath), "new.md"), "new reference\n")
	root := t.TempDir()
	if err := installGuidance(root, old); err != nil {
		t.Fatal(err)
	}
	agents := filepath.Join(root, "AGENTS.md")
	write(agents, "private team rules\n")
	target := filepath.Join(root, filepath.FromSlash(skillPath))
	assertTree := func(m moduleInfo) {
		t.Helper()
		got, err := regularTree(target)
		want, e := skillTree(m)
		if err != nil || e != nil || !sameTree(got, want) {
			t.Fatal("unexpected installed tree", err, e)
		}
	}
	if err := syncSkill(root, old, next, false); err != nil {
		t.Fatal(err)
	}
	assertTree(old)
	if err := syncSkill(root, old, next, true); err != nil {
		t.Fatal(err)
	}
	assertTree(next)
	if err := syncSkill(root, old, next, true); err != nil {
		t.Fatal(err)
	}
	assertTree(next)
	if err := syncSkill(root, next, old, true); err != nil {
		t.Fatal(err)
	}
	assertTree(old)
	data, err := os.ReadFile(agents)
	if err != nil || string(data) != "private team rules\n" {
		t.Fatal("team rules changed", err)
	}
	write(filepath.Join(target, "SKILL.md"), "local changes\n")
	if err := syncSkill(root, old, next, true); err == nil {
		t.Fatal("local modification overwritten")
	}
	data, err = os.ReadFile(filepath.Join(target, "SKILL.md"))
	if err != nil || string(data) != "local changes\n" {
		t.Fatal("local modification lost", err)
	}
}

func TestSkillSyncRejectsSymlink(t *testing.T) {
	old, next := fixture(t), fixture(t)
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, ".agents")); err != nil {
		t.Skip(err)
	}
	if err := syncSkill(root, old, next, true); err == nil {
		t.Fatal("symlink accepted")
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatal("external path changed", err)
	}
}
