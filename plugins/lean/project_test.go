package lean

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBoundedLeanOutput(t *testing.T) {
	var output boundedLeanOutput
	p := []byte(strings.Repeat("x", 128<<10))
	if n, err := output.Write(p); err != nil || n != len(p) || output.buffer.Len() != 64<<10 {
		t.Fatalf("bounded write: n=%d err=%v len=%d", n, err, output.buffer.Len())
	}
	if n, err := output.Write(p); err != nil || n != len(p) || output.buffer.Len() != 64<<10 {
		t.Fatalf("second bounded write: n=%d err=%v len=%d", n, err, output.buffer.Len())
	}
}

func TestProjectCheckFailure(t *testing.T) {
	p := Project{Dir: t.TempDir(), Lake: "nonexistent-lean-fixture"}
	if _, err := p.Check(context.Background(), "theorem example : True := by trivial", time.Second); err == nil {
		t.Fatal("missing executable accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := p.Check(ctx, "theorem example : True := by trivial", time.Second); err == nil {
		t.Fatal("cancelled check accepted")
	}
}

func TestOpenProjectIdentity(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{"lean-toolchain": "fixture", "lake-manifest.json": "{}", "lakefile.toml": "name = \"fixture\""} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// A dummy executable suffices for identity calculation; nothing is run.
	name := "lake"
	if filepath.Separator == '\\' {
		name += ".exe"
	}
	if err := os.WriteFile(filepath.Join(dir, name), nil, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	first, err := OpenProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lake-manifest.json"), []byte("{\"changed\":true}"), 0600); err != nil {
		t.Fatal(err)
	}
	second, err := OpenProject(dir)
	if err != nil || first.Identity == second.Identity {
		t.Fatalf("identity not updated: %v", err)
	}
}
