package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func reviewFixture(t *testing.T) reviewSnapshot {
	t.Helper()
	root := t.TempDir()
	ctx := context.Background()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git: %s %v", out, err)
		}
	}
	write := func(path, content string) {
		t.Helper()
		p := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	git("config", "user.name", "fixture")
	git("config", "user.email", "fixture@example.invalid")
	write("src/capabilities.json", "{}\n")
	write("plugins/catalog.json", "cache: existing Delete\n")
	write("AGENTS.md", "Reuse the framework.\n")
	write("plugins/cache/store.go", "package cache\nfunc Delete() {}\n")
	git("add", ".")
	git("commit", "-qm", "base")
	write("examples/demo/cache.go", "package demo\nfunc Delete() {}\n")
	git("add", ".")
	write("examples/demo/cache.go", "UNSTAGED\n")
	s, err := snapshotReview(ctx, root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(s.diff, "UNSTAGED") || !strings.Contains(s.diff, "func Delete() {}") || !strings.Contains(s.catalog, "existing Delete") {
		t.Fatal("wrong snapshot")
	}
	return s
}

func TestReviewEvidenceAndFailure(t *testing.T) {
	s := reviewFixture(t)
	ctx := context.Background()
	selection := reviewSelection{Reads: []reviewRead{{"target", "examples/demo/cache.go", 1, 20}, {"base", "plugins/cache/store.go", 1, 20}}}
	f := reviewFinding{Severity: "medium", Side: "target", Path: "examples/demo/cache.go", Line: 2, Evidence: "func Delete() {}", Problem: "Duplicates existing operation", Fix: "Reuse cache.Delete"}
	for _, tc := range []struct {
		name     string
		answer   reviewAnswer
		failure  bool
		wantPass bool
	}{
		{"finding", reviewAnswer{true, "duplicate", []reviewFinding{f}}, false, true},
		{"clean", reviewAnswer{true, "no findings", []reviewFinding{}}, false, true},
		{"incomplete", reviewAnswer{false, "insufficient context", []reviewFinding{}}, false, false},
		{"missing findings", reviewAnswer{true, "no findings", nil}, false, false},
		{"transport failure", reviewAnswer{}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := reviewModel{
				selectReads: func(_ context.Context, prompt string, validate func(reviewSelection) error) (reviewSelection, error) {
					if !strings.Contains(prompt, "framework maintainer") || !strings.Contains(prompt, "plugins/cache/store.go") {
						t.Fatal("missing role or source discovery")
					}
					if !strings.Contains(prompt, "typed policy/option on the existing contract") || !strings.Contains(prompt, "forced unification of independent responsibilities") {
						t.Fatal("missing parameter-first convergence review")
					}
					if !strings.Contains(prompt, "first-time application developer") || !strings.Contains(prompt, "minimal executable call") || !strings.Contains(prompt, "another facade just to simplify navigation") {
						t.Fatal("missing first-use review")
					}
					if !strings.Contains(prompt, "canonical business entry point") || !strings.Contains(prompt, "retire superseded unpublished entry points") {
						t.Fatal("missing canonical entry-point review")
					}
					return selection, validate(selection)
				},
				inspect: func(_ context.Context, prompt string, validate func(reviewAnswer) error) (reviewAnswer, error) {
					if strings.Contains(prompt, "UNSTAGED") || !strings.Contains(prompt, "2: func Delete() {}") {
						t.Fatal("missing immutable source evidence")
					}
					if tc.failure {
						return reviewAnswer{}, errors.New("model unavailable")
					}
					return tc.answer, validate(tc.answer)
				},
			}
			dir := t.TempDir()
			v := s.execute(ctx, check{Name: "review-architecture"}, dir, model)
			if v.Passed != tc.wantPass {
				t.Fatalf("verdict: %+v", v)
			}
			if tc.name == "finding" {
				if raw, err := os.ReadFile(filepath.Join(dir, "review-architecture.json")); err != nil || !strings.Contains(string(raw), "Duplicates existing operation") {
					t.Fatalf("missing evidence: %s %v", raw, err)
				}
			}
		})
	}
	if err := s.validateSelection(reviewSelection{Reads: []reviewRead{{"target", "../../etc/passwd", 1, 2}}}); err == nil {
		t.Fatal("untracked source accepted")
	}
	if err := s.validateSelection(reviewSelection{Reads: []reviewRead{{"base", "plugins/cache/store.go", 1, 2}}}); err == nil {
		t.Fatal("review of unchanged source alone accepted")
	}
	_, lines, err := s.readEvidence(ctx, selection)
	if err != nil {
		t.Fatal(err)
	}
	f.Evidence = "invented line"
	if err := validateReview(reviewAnswer{true, "fake", []reviewFinding{f}}, lines); err == nil {
		t.Fatal("invented evidence accepted")
	}
}

func TestReviewGitRejectsOversize(t *testing.T) {
	s := reviewFixture(t)
	if raw, err := reviewGit(context.Background(), s.root, 4, "ls-tree", "-r", s.target); err == nil || raw != "" {
		t.Fatalf("oversized source accepted: %q %v", raw, err)
	}
}
