package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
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
	const target = "v0.2.1-0.20260101000000-abcdefabcdef"
	for _, version := range []string{"v0.1.0", "v0.2.0", target} {
		base := filepath.Join(proxy, filepath.FromSlash(frameworkModule), "@v", version)
		mod := "module " + frameworkModule + "\n\ngo 1.23.0\n"
		write(base+".mod", []byte(mod))
		write(base+".info", []byte(fmt.Sprintf(`{"Version":%q,"Time":"2026-01-01T00:00:00Z"}`, version)))
		f, err := os.Create(base + ".zip")
		if err != nil {
			t.Fatal(err)
		}
		z := zip.NewWriter(f)
		for name, value := range map[string]string{"go.mod": mod, "app.go": "package stepharbor\n", skillPath + "/SKILL.md": version, skillPath + "/references/development.md": "development"} {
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
	versions := filepath.Join(proxy, filepath.FromSlash(frameworkModule), "@v")
	write(filepath.Join(versions, "main.info"), []byte(fmt.Sprintf(`{"Version":%q,"Time":"2026-01-01T00:00:00Z"}`, target)))
	write(filepath.Join(versions, "list"), []byte("v0.1.0\nv0.2.0\n"))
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
	write(filepath.Join(root, skillPath, "SKILL.md"), []byte("v0.1.0"))
	write(filepath.Join(root, skillPath, "references/development.md"), []byte("development"))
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
	if err := changeModule(ctx, root, "v0.3.0", "", false); err == nil {
		t.Fatal("missing version accepted")
	}
	if _, _, err := cleanModuleSnapshot(ctx, root); err != nil {
		t.Fatal("failed candidate modified original files", err)
	}
	for _, tc := range []struct {
		requested, resolved string
		noStable            bool
	}{
		{"v0.2.0", "v0.2.0", false}, {target, target, false}, {"main", target, false}, {"latest", "v0.2.0", false}, {"latest", target, true},
	} {
		if tc.noStable {
			write(filepath.Join(versions, "list"), nil)
			write(filepath.Join(filepath.Dir(versions), "@latest"), []byte(fmt.Sprintf(`{"Version":%q,"Time":"2026-01-01T00:00:00Z"}`, target)))
		}
		version := tc.requested
		out, err := os.CreateTemp(t.TempDir(), "preview-*")
		if err != nil {
			t.Fatal(err)
		}
		original := os.Stdout
		os.Stdout = out
		err = changeModule(ctx, root, version, "", true)
		os.Stdout = original
		if closeErr := out.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(out.Name())
		if err != nil {
			t.Fatal(err)
		}
		var report struct {
			Target             string            `json:"target"`
			RequestedTarget    string            `json:"requested_target"`
			ApplyCommand       string            `json:"apply_command"`
			TargetVerified     bool              `json:"target_verified"`
			DependencyChanges  []selectionChange `json:"dependency_changes"`
			Skill              skillImpact       `json:"skill"`
			APICompatibility   string            `json:"api_compatibility"`
			ModuleFilesChanged []string          `json:"module_files_changed"`
		}
		if err := json.Unmarshal(raw, &report); err != nil {
			t.Fatal(err, string(raw))
		}
		if report.Target != tc.resolved || report.RequestedTarget != version || report.ApplyCommand != "stepharbor update --apply --to "+tc.resolved || !report.TargetVerified || report.APICompatibility != "not_checked" || len(report.ModuleFilesChanged) != 2 || report.Skill.Installed != "sync_required" || len(report.Skill.Changed) != 1 || len(report.DependencyChanges) != 1 || report.DependencyChanges[0].After == nil || report.DependencyChanges[0].After.Version != tc.resolved {
			t.Fatalf("unexpected preview: %s", raw)
		}
		if git("status", "--porcelain") != "" {
			t.Fatal("preview modified project files")
		}
	}
	// Moving references are preview-only, even if they were previously resolved.
	for _, ref := range []string{"main", "latest"} {
		if err := changeModule(ctx, root, ref, "", false); err == nil {
			t.Fatalf("apply accepted floating reference %s", ref)
		}
	}
	write(filepath.Join(versions, "main.info"), []byte(`{"Version":"v0.2.0","Time":"2026-01-01T00:00:00Z"}`))
	if err := changeModule(ctx, root, target, "", false); err != nil {
		t.Fatal(err)
	}
	if got := run(candidateGo(ctx, root, "list", "-m", "-f", "{{.Version}}", frameworkModule)); got != target {
		t.Fatal(got)
	}
	if err := changeModule(ctx, root, "", old, false); err == nil {
		t.Fatal("uncommitted upgrade accepted for rollback")
	}
	if err := changeModule(ctx, root, "v0.1.0", "", true); err == nil {
		t.Fatal("uncommitted upgrade accepted for preview")
	}
	git("add", "go.mod", "go.sum")
	git("commit", "-qm", "upgrade")
	if err := changeModule(ctx, root, "", old, false); err != nil {
		t.Fatal(err)
	}
	for i, name := range moduleFiles {
		got, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || !bytes.Equal(got, before.data[i]) {
			t.Fatal("rollback did not restore exact bytes", name, err)
		}
	}
}

func TestValidUpdateTarget(t *testing.T) {
	for _, v := range []string{"v0.1.0", "v1.2.3", "v0.0.0-20261208151628-c6ceb0260304", "v1.2.4-0.20261208151628-c6ceb0260304", "v0.2.0-rc.1.0.20261208151628-c6ceb0260304"} {
		if !validUpdateTarget(v) {
			t.Fatalf("rejected %q", v)
		}
	}
	for _, v := range []string{"main", "latest", "2026-12-09T03:31:06.68426559Z", "c6ceb0260304", "v0.1.0-rc.1", "v0.0.0-20261308151628-c6ceb0260304", "v0.0.0-20261208151628-c6ceb026030", "v2.0.0", "v0.01.0", "v0.0.0-20261208151628-c6ceb0260304;cmd"} {
		if validUpdateTarget(v) {
			t.Fatalf("accepted %q", v)
		}
	}
}
