package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestQualityStagedBytes(t *testing.T) {
	ctx := context.Background()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip(err)
	}
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	git("init", "-q")
	p := filepath.Join(root, "file with spaces.go")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(s), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("package fixture\nfunc F( ){ }\n")
	git("add", "file with spaces.go")
	write("package fixture\n\nfunc F() {}\n")
	formatter, err := formatterPath(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := stagedFormat(ctx, root, formatter); err == nil || !strings.Contains(err.Error(), "unformatted") {
		t.Fatal("unformatted index accepted", err)
	}
	git("add", "file with spaces.go")
	if err := stagedFormat(ctx, root, formatter); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerHookOwnership(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pre-commit")
	if err := os.WriteFile(path, []byte("custom hook"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"install", "uninstall"} {
		if err := manageHookFile(path, action); err == nil {
			t.Fatal("custom hook changed", action)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "custom hook" {
		t.Fatal(err, string(data))
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"install", "install", "status", "uninstall", "uninstall"} {
		if err := manageHookFile(path, action); err != nil {
			t.Fatal(action, err)
		}
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("hook not removed", err)
	}
}

func TestQualityModuleBoundary(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"nested", "vendor", ".cache"} {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "bad.go"), []byte("not Go"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "nested", "go.mod"), []byte("module example.com/nested\n"), 0644); err != nil {
		t.Fatal(err)
	}
	formatter, err := formatterPath(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if err := moduleFormat(context.Background(), root, formatter); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bad.go"), []byte("package fixture\nfunc F( ){ }\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := moduleFormat(context.Background(), root, formatter); err == nil {
		t.Fatal("unformatted root file accepted")
	}
}

func TestInstallConsumerCI(t *testing.T) {
	root := t.TempDir()
	ref := strings.Repeat("a", 40)
	for _, invalid := range []struct {
		ref       string
		cgo, race bool
	}{{"main", false, false}, {ref, false, true}} {
		if err := installConsumerCI(root, invalid.ref, invalid.cgo, invalid.race); err == nil {
			t.Fatal("invalid workflow accepted", invalid)
		}
	}
	if err := installConsumerCI(root, ref, true, true); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, ".github", "workflows", "stepharbor-consumer.yml")
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "consumer-ci.yml@"+ref) || !strings.Contains(string(data), "race: true") {
		t.Fatal(err, string(data))
	}
	if err := installConsumerCI(root, ref, false, false); err == nil {
		t.Fatal("existing workflow overwritten")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(data) {
		t.Fatal("existing workflow changed", err)
	}
}
