package main

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestModuleUpdateAndRollback(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip(err)
	}
	root, proxy := t.TempDir(), t.TempDir()
	write := func(path string, data []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, version := range []string{"v0.1.0", "v0.2.0"} {
		base := filepath.Join(proxy, filepath.FromSlash(frameworkModule), "@v", version)
		mod := "module " + frameworkModule + "\n\ngo 1.23.0\n"
		write(base+".mod", []byte(mod))
		write(base+".info", []byte(fmt.Sprintf(`{"Version":%q,"Time":"2026-01-01T00:00:00Z"}`, version)))
		f, err := os.Create(base + ".zip")
		if err != nil {
			t.Fatal(err)
		}
		z := zip.NewWriter(f)
		for name, value := range map[string]string{"go.mod": mod, "app.go": "package stepharbor\n"} {
			w, err := z.Create(frameworkModule + "@" + version + "/" + name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write([]byte(value)); err != nil {
				t.Fatal(err)
			}
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	// Use a file proxy on all platforms, including Windows drive letters.
	proxyPath := filepath.ToSlash(proxy)
	if !strings.HasPrefix(proxyPath, "/") {
		proxyPath = "/" + proxyPath
	}
	t.Setenv("GOPROXY", "file://"+proxyPath)
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GONOSUMDB", "*")
	t.Setenv("GONOPROXY", "none")
	t.Setenv("GOMODCACHE", t.TempDir())
	t.Cleanup(func() {
		cmd := candidateGo(context.Background(), root, "clean", "-modcache")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("clean temporary module cache: %v: %s", err, out)
		}
	})
	t.Setenv("GOTOOLCHAIN", "local")
	write(filepath.Join(root, "go.mod"), []byte("module example.com/consumer\n\ngo 1.23.0\n\nrequire "+frameworkModule+" v0.1.0\n"))
	write(filepath.Join(root, "main.go"), []byte("package main\nimport _ \""+frameworkModule+"\"\nfunc main() {}\n"))
	ctx := context.Background()
	run := func(cmd *exec.Cmd) string {
		t.Helper()
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	git := func(args ...string) string { return run(exec.Command("git", args...)) }
	run(candidateGo(ctx, root, "mod", "tidy"))
	git("init", "-q")
	git("config", "core.autocrlf", "false")
	git("config", "user.email", "test@example.invalid")
	git("config", "user.name", "Test")
	git("add", ".")
	git("commit", "-qm", "before")
	old := git("rev-parse", "HEAD")
	before, _, err := cleanModuleSnapshot(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := changeModule(ctx, root, "v0.3.0", ""); err == nil {
		t.Fatal("missing version accepted")
	}
	if _, _, err := cleanModuleSnapshot(ctx, root); err != nil {
		t.Fatal("failed candidate modified original files", err)
	}
	if err := changeModule(ctx, root, "v0.2.0", ""); err != nil {
		t.Fatal(err)
	}
	if got := run(candidateGo(ctx, root, "list", "-m", "-f", "{{.Version}}", frameworkModule)); got != "v0.2.0" {
		t.Fatal(got)
	}
	if err := changeModule(ctx, root, "", old); err == nil {
		t.Fatal("uncommitted upgrade accepted for rollback")
	}
	git("add", "go.mod", "go.sum")
	git("commit", "-qm", "upgrade")
	if err := changeModule(ctx, root, "", old); err != nil {
		t.Fatal(err)
	}
	for i, name := range moduleFiles {
		got, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || !bytes.Equal(got, before.data[i]) {
			t.Fatal("rollback did not restore exact bytes", name, err)
		}
	}
}
