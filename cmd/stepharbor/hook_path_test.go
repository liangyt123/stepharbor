package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestConsumerHookGitPaths(t *testing.T) {
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip(err)
	}
	if runtime.GOOS != "windows" {
		// Simulate legacy Git ignoring the absolute-path option. All other
		// commands use the real repository and Git executable.
		shim := t.TempDir()
		script := `#!/bin/sh
if [ "$1" = rev-parse ] && [ "$2" = --path-format=absolute ]; then
    printf '%s\n' '.git/hooks/pre-commit'
    exit 0
fi
exec "$STEPHARBOR_TEST_REAL_GIT" "$@"
`
		if err := os.WriteFile(filepath.Join(shim, "git"), []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("STEPHARBOR_TEST_REAL_GIT", realGit)
		t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_COUNT", "0")
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "repo with spaces")
	if err := os.Mkdir(root, 0755); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "--template=")
	if err := os.MkdirAll(filepath.Join(root, ".git", "hooks"), 0755); err != nil {
		t.Fatal(err)
	}
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-qm", "initial")
	path := filepath.Join(root, ".git", "hooks", "pre-commit")
	nested := filepath.Join(root, "nested")
	if err := os.Mkdir(nested, 0755); err != nil {
		t.Fatal(err)
	}
	worktree := filepath.Join(t.TempDir(), "linked worktree")
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(cwd); err != nil {
			t.Error(err)
		}
	})
	if err := os.Chdir(nested); err != nil {
		t.Fatal(err)
	}
	if err := manageHook(ctx, "install"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != consumerHook {
		t.Fatal(err, string(data))
	}
	git("worktree", "add", "--detach", worktree, "HEAD")
	if err := os.Chdir(worktree); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"status", "uninstall"} {
		if err := manageHook(ctx, action); err != nil {
			t.Fatal(action, err)
		}
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("shared hook not removed", err)
	}
	git("config", "core.hooksPath", "custom-hooks")
	if err := manageHook(ctx, "install"); err == nil || !strings.Contains(err.Error(), "existing core.hooksPath") {
		t.Fatal("custom hooksPath accepted", err)
	}
}
