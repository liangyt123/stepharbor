package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T) moduleInfo {
	t.Helper()
	root := t.TempDir()
	for name, content := range map[string]string{
		"AGENTS.md":                              "framework rules\n",
		"src/capabilities.json":                  "{}\n",
		"plugins/catalog.json":                   "{}\n",
		skillPath + "/SKILL.md":                  "skill\n",
		skillPath + "/references/development.md": "development\n",
	} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return moduleInfo{Path: frameworkModule, Dir: root, Version: "v0.1.0"}
}

func TestInstallGuidance(t *testing.T) {
	m := fixture(t)
	root := t.TempDir()
	if err := installGuidance(root, m); err != nil {
		t.Fatal(err)
	}
	if err := installGuidance(root, m); err != nil {
		t.Fatal(err)
	}
	want, err := regularTree(filepath.Join(m.Dir, filepath.FromSlash(skillPath)))
	if err != nil {
		t.Fatal(err)
	}
	got, err := regularTree(filepath.Join(root, filepath.FromSlash(skillPath)))
	if err != nil || !sameTree(want, got) {
		t.Fatal("installed tree differs", err)
	}
	if _, err := os.Stat(filepath.Join(root, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
}

func TestInstallGuidancePreservesTeamRules(t *testing.T) {
	m := fixture(t)
	root := t.TempDir()
	agents := filepath.Join(root, "AGENTS.md")
	if err := os.WriteFile(agents, []byte("team instructions\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := installGuidance(root, m); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(agents)
	if err != nil || !bytes.HasPrefix(got, []byte("team instructions\n")) || strings.Count(string(got), skillPath+"/SKILL.md") != 1 {
		t.Fatal("team instructions overwritten or navigation missing", err)
	}
	if err := installGuidance(root, m); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(agents)
	if err != nil || !bytes.Equal(got, after) {
		t.Fatal("repeated init changed existing navigation", err)
	}
	skill := filepath.Join(root, filepath.FromSlash(skillPath), "SKILL.md")
	if err := os.WriteFile(skill, []byte("local changes\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := installGuidance(root, m); err == nil {
		t.Fatal("changed Skill accepted")
	}
	got, err = os.ReadFile(skill)
	if err != nil || string(got) != "local changes\n" {
		t.Fatal("changed Skill overwritten", err)
	}
}

func TestInstallGuidanceRejectsSymlink(t *testing.T) {
	m := fixture(t)
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, ".agents")); err != nil {
		t.Skip(err)
	}
	if err := installGuidance(root, m); err == nil {
		t.Fatal("symlink accepted")
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatal("external directory modified", err)
	}
}

func TestInstallGuidanceRequiresCompleteSource(t *testing.T) {
	m := fixture(t)
	root := t.TempDir()
	if err := os.Remove(filepath.Join(m.Dir, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	if err := installGuidance(root, m); err == nil {
		t.Fatal("incomplete source accepted")
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatal("project modified before validation", err)
	}
}

func TestAgentNavigationPreservesCustomReference(t *testing.T) {
	for _, input := range []string{
		"# Private rules\nRead .agents/skills/stepharbor/SKILL.md before editing.\n",
		"# Private rules\r\nRead .agents\\skills\\stepharbor\\SKILL.md before editing.",
	} {
		path := filepath.Join(t.TempDir(), "AGENTS.md")
		if err := os.WriteFile(path, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		if err := ensureAgentNavigation(path); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != input {
			t.Fatal("custom navigation changed", err)
		}
	}
}

func TestAgentNavigationAppendLineEndings(t *testing.T) {
	for _, input := range []string{"Team rules", "Team rules\n", "# Private\r\nTeam rules\r\n", ""} {
		path := filepath.Join(t.TempDir(), "AGENTS.md")
		if err := os.WriteFile(path, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		if err := ensureAgentNavigation(path); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil || !bytes.HasPrefix(got, []byte(input)) || strings.Count(string(got), skillPath+"/SKILL.md") != 1 {
			t.Fatal("original rules not preserved", err)
		}
		if input == "Team rules" && !strings.HasPrefix(string(got), "Team rules\n\n## StepHarbor development") {
			t.Fatal("missing heading separator")
		}
		if strings.Contains(input, "\r\n") && strings.Contains(strings.ReplaceAll(string(got), "\r\n", ""), "\n") {
			t.Fatal("mixed line endings")
		}
		if err := ensureAgentNavigation(path); err != nil {
			t.Fatal(err)
		}
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, after) {
			t.Fatal("duplicate navigation", err)
		}
	}
}

func TestAgentNavigationRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "AGENTS.md")
	if err := os.WriteFile(outside, []byte("private rules"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "AGENTS.md")
	if err := os.Symlink(outside, path); err != nil {
		t.Skip(err)
	}
	if err := ensureAgentNavigation(path); err == nil {
		t.Fatal("symlink accepted")
	}
	got, err := os.ReadFile(outside)
	if err != nil || string(got) != "private rules" {
		t.Fatal("external file changed", err)
	}
}
