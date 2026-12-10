package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Use the real repository guidance rather than a synthetic Skill for the new
// consumer path. This checks packaging and navigation, not model compliance.
func TestConsumerSkillFastPath(t *testing.T) {
	source, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	current := moduleInfo{Path: frameworkModule, Dir: source, Version: "v0.2.0"}
	root := t.TempDir()
	if err := installGuidance(root, current); err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(root, filepath.FromSlash(skillPath))
	skill, err := os.ReadFile(filepath.Join(installed, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(skill) > 8*1024 {
		t.Fatalf("consumer entry grew to %d bytes; move maintainer detail into references", len(skill))
	}
	for _, marker := range []string{
		"## Consumer fast path", "## Escalate only on evidence", "Stop discovery",
		"references/maintainer.md", "references/iteration.md", "references/performance.md",
	} {
		if !bytes.Contains(skill, []byte(marker)) {
			t.Errorf("consumer guidance missing %q", marker)
		}
	}
	for _, ref := range []string{"maintainer.md", "development.md", "operator.md", "math-research.md", "iteration.md", "performance.md"} {
		if data, err := os.ReadFile(filepath.Join(installed, "references", ref)); err != nil || len(data) == 0 {
			t.Fatalf("installed reference %s missing: %v", ref, err)
		}
	}
	navigation, err := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if err != nil || !strings.Contains(string(navigation), "consumer fast path") || strings.Contains(string(navigation), "Read its AGENTS.md, Skill, capability indexes") {
		t.Fatal("obsolete or missing consumer navigation", err)
	}

	// A prior installation with legacy navigation can synchronize the Skill
	// without rewriting team-owned instructions.
	old := fixture(t)
	legacyRoot := t.TempDir()
	if err := installGuidance(legacyRoot, old); err != nil {
		t.Fatal(err)
	}
	legacyAgents := filepath.Join(legacyRoot, "AGENTS.md")
	legacy := []byte("# Team rules\nRead .agents/skills/stepharbor/SKILL.md.\nRead its AGENTS.md, Skill, capability indexes and relevant source/tests before editing.\n")
	if err := os.WriteFile(legacyAgents, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	if err := syncSkill(legacyRoot, old, current, true); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(legacyRoot, filepath.FromSlash(skillPath), "SKILL.md"))
	if err != nil || !bytes.Equal(got, skill) {
		t.Fatal("synchronized consumer entry differs", err)
	}
	iteration := filepath.Join("references", "iteration.md")
	got, err = os.ReadFile(filepath.Join(legacyRoot, filepath.FromSlash(skillPath), iteration))
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join(installed, iteration))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatal("synchronized iteration reference differs", err)
	}
	got, err = os.ReadFile(legacyAgents)
	if err != nil || !bytes.Equal(got, legacy) {
		t.Fatal("legacy team navigation rewritten", err)
	}
}
