package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func testEnvironmentProbe(t *testing.T, cgo, deps string, installed ...string) environmentProbe {
	t.Helper()
	root := t.TempDir()
	return environmentProbe{
		lookPath: func(name string) (string, error) {
			for _, tool := range installed {
				if tool == name {
					return filepath.Join(root, "private", name), nil
				}
			}
			return "", errors.New("private missing executable path")
		},
		goOutput: func(_ context.Context, dir string, args ...string) ([]byte, error) {
			if args[0] == "env" {
				return json.Marshal(map[string]string{"GOVERSION": "go1.25.0", "GOMOD": filepath.Join(root, "go.mod"), "CGO_ENABLED": cgo, "CC": "cc"})
			}
			if dir != root {
				t.Fatalf("wrong module directory: %s", dir)
			}
			if strings.Contains(strings.Join(args, " "), "-deps") {
				return []byte(deps), nil
			}
			return json.Marshal(moduleInfo{Path: frameworkModule, Version: "v0.1.0", Dir: root})
		},
	}
}

func TestEnvironmentProfiles(t *testing.T) {
	ctx := context.Background()
	p := testEnvironmentProbe(t, "0", "", "go")
	if r := collectEnvironment(ctx, "development", nil, p); !r.ready() {
		t.Fatal(r)
	}
	if r := collectEnvironment(ctx, "development", []string{"docker"}, p); r.ready() {
		t.Fatal("missing explicitly required tool accepted", r)
	}
	if r := collectEnvironment(ctx, "contribute", nil, p); r.ready() {
		t.Fatal("contribution accepted without Git", r)
	}
	if r := collectEnvironment(ctx, "cli", nil, testEnvironmentProbe(t, "0", "")); !r.ready() {
		t.Fatal("standalone CLI requires development tools", r)
	}
}

func TestEnvironmentBuildDependencies(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, cgo, deps string
		tools           []string
		ready           bool
		warning         bool
	}{
		{"pure-go", "0", "", []string{"go"}, true, false},
		{"native", "1", "cgo", []string{"go", "cc"}, true, false},
		{"missing-compiler", "1", "cgo sqlite", []string{"go"}, false, false},
		{"sqlite-stub", "0", "sqlite", []string{"go"}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := collectEnvironment(ctx, "build", nil, testEnvironmentProbe(t, tc.cgo, tc.deps, tc.tools...))
			if r.ready() != tc.ready {
				t.Fatal(r)
			}
			warning := false
			for _, check := range r.Checks {
				warning = warning || check.Name == "sqlite-driver" && check.Status == "warning"
			}
			if warning != tc.warning {
				t.Fatal(r)
			}
		})
	}
}

func TestEnvironmentRedactsErrors(t *testing.T) {
	p := testEnvironmentProbe(t, "0", "", "go")
	p.goOutput = func(context.Context, string, ...string) ([]byte, error) {
		return nil, errors.New("https://private.example/token123")
	}
	r := collectEnvironment(context.Background(), "development", nil, p)
	raw, err := json.Marshal(r)
	if err != nil || r.ready() || strings.Contains(string(raw), "private") || strings.Contains(string(raw), "token123") {
		t.Fatal(string(raw), err)
	}
}

func TestEnvironmentServeProfile(t *testing.T) {
	r := collectEnvironment(context.Background(), "serve", nil, testEnvironmentProbe(t, "0", ""))
	if r.ready() != sqliteServiceEnabled {
		t.Fatal(r)
	}
}

func TestEnvironmentOfflineCommand(t *testing.T) {
	// Invalid Go arguments must fail quickly without starting a download.
	if _, err := inspectGo(context.Background(), t.TempDir(), "invalid-stepharbor-command"); err == nil {
		t.Fatal("invalid command accepted")
	}
}
