package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func contributionGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, raw)
	}
	return strings.TrimSpace(string(raw))
}
func contributionTestRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	contributionGit(t, dir, "init", "-q")
	contributionGit(t, dir, "config", "user.name", "Synthetic Test")
	contributionGit(t, dir, "config", "user.email", "test@example.com")
	contributionGit(t, dir, "config", "commit.gpgsign", "false")
	return dir
}
func contributionTestCWD(t *testing.T, dir string) {
	t.Helper()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(old); err != nil {
			t.Error(err)
		}
	})
}
func TestContributionPublicationPolicy(t *testing.T) {
	ctx := context.Background()
	dir := contributionTestRepo(t)
	contributionTestCWD(t, dir)
	p := validProposal()
	if err := authorizeContribution(ctx, p); err == nil {
		t.Fatal("default permitted publication")
	}
	contributionGit(t, dir, "config", "--local", "--add", "stepharbor.contributionAllow", "bug")
	if err := authorizeContribution(ctx, p); err == nil {
		t.Fatal("ungranted kind allowed")
	}
	contributionGit(t, dir, "config", "--local", "--add", "stepharbor.contributionAllow", "rule")
	if err := authorizeContribution(ctx, p); err != nil {
		t.Fatal(err)
	}
	contributionGit(t, dir, "config", "--local", "--add", "stepharbor.contributionDeny", "private.example.test")
	for _, value := range []string{"PRIVATE.EXAMPLE.TEST", "ghp_" + strings.Repeat("a", 36), "-----BEGIN " + "PRIVATE KEY-----", "https://user:secret@example.com"} {
		q := p
		q.Gap = value
		if err := authorizeContribution(ctx, q); err == nil || strings.Contains(err.Error(), value) {
			t.Fatal("credential/marker not safely rejected")
		}
	}
	contributionGit(t, dir, "config", "--local", "--add", "stepharbor.contributionAllow", "*")
	if err := authorizeContribution(ctx, p); err == nil {
		t.Fatal("invalid policy accepted")
	}
}
func TestContributionPatchHistory(t *testing.T) {
	ctx := context.Background()
	consumer := contributionTestRepo(t)
	framework := contributionTestRepo(t)
	contributionTestCWD(t, consumer)
	contributionGit(t, consumer, "config", "--local", "--add", "stepharbor.contributionDeny", "private.example.test")
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(framework, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	commit := func() {
		t.Helper()
		contributionGit(t, framework, "add", ".")
		contributionGit(t, framework, "commit", "-qm", "synthetic patch")
	}
	write("go.mod", "module "+frameworkModule+"\n\ngo 1.23.0\n")
	commit()
	base := contributionGit(t, framework, "rev-parse", "HEAD")
	write("generic.go", "package generic\n")
	commit()
	var out bytes.Buffer
	if err := checkContributionPatch(ctx, framework, base, &out); err != nil {
		t.Fatal(err)
	}
	if err := checkContributionPatch(ctx, consumer, base, &out); err == nil {
		t.Fatal("downstream accepted as framework")
	}
	write("generic.go", "package generic\n// private.example.test\n")
	commit()
	write("generic.go", "package generic\n")
	commit()
	if err := checkContributionPatch(ctx, framework, base, &out); err == nil || strings.Contains(err.Error(), "private.example.test") {
		t.Fatal("intermediate private commit not rejected")
	}
	clean := contributionGit(t, framework, "rev-parse", "HEAD")
	write("binary.dat", "\x00\xff")
	commit()
	if err := checkContributionPatch(ctx, framework, clean, &out); err == nil {
		t.Fatal("binary patch accepted")
	}
}
