package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestArtifactDirectoryUsesRunnerTemp(t *testing.T) {
	root := t.TempDir()
	t.Setenv("RUNNER_TEMP", root)

	dir, err := artifactDirectory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if filepath.Dir(dir) != root {
		t.Fatalf("artifact directory %q is not under RUNNER_TEMP %q", dir, root)
	}
}

func TestArtifactDirectoryFallsBackToSystemTemp(t *testing.T) {
	t.Setenv("RUNNER_TEMP", "")

	dir, err := artifactDirectory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if filepath.Dir(dir) != os.TempDir() {
		t.Fatalf("artifact directory %q is not under system temp %q", dir, os.TempDir())
	}
}
