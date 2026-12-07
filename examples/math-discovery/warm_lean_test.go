package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/plugins/lean"
)

func TestWarmDiagnosticsReady(t *testing.T) {
	v := 1
	info := lean.Diagnostic{Severity: 3, Message: "'research_goal' does not depend on any axioms"}
	for _, tc := range []struct {
		name string
		d    *lean.PublishedDiagnostics
		want bool
	}{
		{"no publication", nil, false},
		{"no version", &lean.PublishedDiagnostics{Diagnostics: []lean.Diagnostic{info}}, false},
		{"no receipt", &lean.PublishedDiagnostics{Version: &v}, false},
		{"ready", &lean.PublishedDiagnostics{Version: &v, Diagnostics: []lean.Diagnostic{info}}, true},
		{"warning", &lean.PublishedDiagnostics{Version: &v, Diagnostics: []lean.Diagnostic{info, {Severity: 2, Message: "warning"}}}, false},
		{"error", &lean.PublishedDiagnostics{Version: &v, Diagnostics: []lean.Diagnostic{info, {Severity: 1, Message: "error"}}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if warmDiagnosticsReady(tc.d) != tc.want {
				t.Fatal("unexpected readiness")
			}
		})
	}
}

// This opt-in test measures actual backend performance, not protocol fixtures.
// It does not require a specific wall-clock threshold on a shared CI runner.
func TestRealLeanWarmSession(t *testing.T) {
	path := os.Getenv("STEPHARBOR_LEAN_PROJECT")
	if path == "" {
		t.Skip("set STEPHARBOR_LEAN_PROJECT to a prepared Lean/Mathlib project")
	}
	project, err := lean.OpenProject(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	start := time.Now()
	session := warmLeanSession(ctx, project)
	if session == nil {
		t.Fatal("real Lean session preflight failed")
	}
	defer session.Close()
	t.Logf("prewarm: %s", time.Since(start))
	check := func(src string) *lean.PublishedDiagnostics {
		t.Helper()
		step, stop := context.WithTimeout(ctx, 60*time.Second)
		defer stop()
		start := time.Now()
		d, err := session.Diagnostics(step, src)
		if err != nil || d == nil || d.Version == nil {
			t.Fatalf("diagnostics=%+v err=%v", d, err)
		}
		t.Logf("warm document version %d: %s", *d.Version, time.Since(start))
		return d
	}
	for _, body := range []string{"theorem research_goal (x : Nat) : x + 0 = x := by simp\n", "theorem research_goal (x : ZMod 7) : x + 0 = x := by simp\n"} {
		src := header + body + footer
		d := check(src)
		audited := false
		for _, item := range d.Diagnostics {
			if item.Severity != 3 {
				t.Fatalf("unexpected warm diagnostic: %+v", item)
			}
			audited = audited || allowedAxioms(item.Message)
		}
		if !audited {
			t.Fatal("missing advisory axiom diagnostic")
		}
		start := time.Now()
		raw, err := project.Check(ctx, src, 180*time.Second)
		if err != nil || !allowedAxioms(string(raw)) {
			t.Fatalf("independent proof check failed: %s (%v)", raw, err)
		}
		t.Logf("independent proof check: %s", time.Since(start))
	}
	check(header + "theorem warm_only : True := by trivial\n")
	d := check(header + "theorem research_goal : True := warm_only\n")
	for _, item := range d.Diagnostics {
		if item.Severity == 1 && strings.Contains(item.Message, "warm_only") {
			return
		}
	}
	t.Fatal("a declaration removed from the document remained visible")
}

// A subprocess fixture checks the actual Session lifecycle, including the
// operator signal. It is not a test of Lean's mathematical correctness.
func TestWarmLeanCacheDeleteAndReload(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux operator reload")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("requires Python RPC fixture")
	}
	dir := t.TempDir()
	lake := filepath.Join(dir, "lake")
	fixture := "#!" + python + "\n" + `import json, os, sys

with open("session-starts", "a") as f:
    f.write(str(os.getpid()) + "\n")

def send(obj):
    data = json.dumps(obj).encode()
    sys.stdout.buffer.write(('Content-Length: %d\r\n\r\n' % len(data)).encode() + data)
    sys.stdout.buffer.flush()

while True:
    line = sys.stdin.buffer.readline()
    if not line:
        break
    length = int(line.split(b':', 1)[1])
    while sys.stdin.buffer.readline().strip():
        pass
    m = json.loads(sys.stdin.buffer.read(length))
    if m.get('method') == 'textDocument/waitForDiagnostics':
        p = m['params']
        send({'jsonrpc':'2.0','method':'textDocument/publishDiagnostics','params':{
            'uri':p['uri'],'version':p['version'],'diagnostics':[{
            'severity':3,'message':"'research_goal' does not depend on any axioms"}]}})
    if 'id' in m:
        send({'jsonrpc':'2.0','id':m['id'],'result':{}})
`
	if err := os.WriteFile(lake, []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"lean-toolchain": "fixture", "lake-manifest.json": "{}", "lakefile.toml": "name = \"fixture\""} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	project, err := lean.OpenProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := Config{Workers: 1, LeanParallel: 1}
	if err := c.prepareParallel(); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(c.parallelContext(context.Background()), 15*time.Second)
	defer stop()
	sessions, closeSessions := startWarmLeanSession(ctx, c, project)
	defer closeSessions()
	ready := func() bool {
		hit, err := sessions.Use(ctx, struct{}{}, func(s *lean.Session) error { return nil })
		return hit && err == nil
	}
	starts := func() int {
		raw, err := os.ReadFile(filepath.Join(dir, "session-starts"))
		if err != nil {
			t.Fatal(err)
		}
		return len(strings.Fields(string(raw)))
	}
	if !ready() || starts() != 1 {
		t.Fatal("missing warmed session")
	}
	if err := sessions.Delete(ctx, struct{}{}); err != nil || ready() {
		t.Fatalf("cache deletion failed: %v", err)
	}
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if err := self.Signal(syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	for !ready() && ctx.Err() == nil {
		time.Sleep(10 * time.Millisecond)
	}
	if !ready() || starts() != 2 {
		t.Fatal("cache was not rebuilt with a fresh session")
	}
	if err := os.WriteFile(filepath.Join(dir, "lake-manifest.json"), []byte(`{"changed":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := checkWarmProject(ctx, project, sessions); err == nil || ready() {
		t.Fatal("changed project did not invalidate the cache")
	}
}
