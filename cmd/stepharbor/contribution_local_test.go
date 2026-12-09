package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalContributionLifecycle(t *testing.T) {
	root := t.TempDir()
	cmd := exec.Command("git", "init", "-q", root)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/consumer\n\ngo 1.23.0\n\nrequire github.com/liangyt123/stepharbor v0.1.0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(old); err != nil {
			t.Error(err)
		}
	})
	cache := t.TempDir()
	versionDir := filepath.Join(cache, "cache", "download", "github.com", "liangyt123", "stepharbor", "@v")
	if err := os.MkdirAll(versionDir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"v0.1.0.mod":  "module github.com/liangyt123/stepharbor\n\ngo 1.23.0\n",
		"v0.1.0.info": `{"Version":"v0.1.0","Time":"2020-01-01T00:00:00Z"}`,
	} {
		if err := os.WriteFile(filepath.Join(versionDir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GOMODCACHE", cache)
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GO111MODULE", "on")
	t.Setenv("GOTOOLCHAIN", "local")
	ctx := context.Background()
	var out bytes.Buffer
	if err := listContributions(ctx, &out); err != nil || strings.TrimSpace(out.String()) != "[]" {
		t.Fatal(out.String(), err)
	}
	p := validProposal()
	p.Schema = 0
	p.FrameworkVersion = ""
	p.Kind = "capability"
	p.Disposition = "extend"
	p.Title = "Support local Windows Docker named pipes"
	p.ClosestContract = "plugins/executor.NewDocker"
	p.Gap = "A local Linux-container daemon can be exposed via a Windows named pipe."
	p.Reproduction = "Use a synthetic named-pipe endpoint; reject remote transports."
	p.Acceptance = "Endpoint tests plus real Docker Desktop isolation verification."
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := prepareContribution(ctx, bytes.NewReader(raw), &out); err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(out.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	gitDir, err := contributionDirectory(ctx, false)
	if err != nil || filepath.Dir(saved.Path) != gitDir {
		t.Fatal(saved, gitDir, err)
	}
	stored, err := loadProposal(saved.Path)
	if err != nil || stored.FrameworkVersion != "v0.1.0" || stored.validate() != nil {
		t.Fatal(stored, err)
	}
	out.Reset()
	if err := prepareContribution(ctx, bytes.NewReader(raw), &out); err != nil {
		t.Fatal("same content should reuse proposal", err)
	}
	var repeated struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(out.Bytes(), &repeated); err != nil || repeated.Path != saved.Path {
		t.Fatal(repeated, err)
	}
	if err := prepareContribution(ctx, strings.NewReader(`{"unknown":true}`), &out); err == nil {
		t.Fatal("invalid JSON accepted")
	}
	p.FrameworkVersion = "v0.0.1"
	stale, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := prepareContribution(ctx, bytes.NewReader(stale), &out); err == nil {
		t.Fatal("stale version accepted")
	}
	paths, err := localContributions(ctx)
	if err != nil || len(paths) != 1 || paths[0] != saved.Path {
		t.Fatal(paths, err)
	}
	out.Reset()
	remindContributions(ctx, &out)
	if !strings.Contains(out.String(), "contribute list") || strings.Contains(out.String(), p.Title) {
		t.Fatal(out.String())
	}
	status, err := gitOutput(ctx, root, "status", "--porcelain", "--untracked-files=all")
	if err != nil || strings.TrimSpace(string(status)) != "?? go.mod" {
		t.Fatal(string(status), err)
	}
	if err := contribution(ctx, []string{"contribute", "issue", saved.Path, "--reviewed", "wrong"}); err == nil {
		t.Fatal("publication without matching review accepted")
	}
}

func TestConsumerHelp(t *testing.T) {
	for _, args := range [][]string{{"help", "contribute"}, {"contribute", "prepare", "--help"}, {"help", "hooks"}, {"init", "--help"}, {"search", "--help"}} {
		if text, ok := commandHelp(args); !ok || !strings.Contains(text, "Usage:") {
			t.Fatal(args, text)
		}
	}
}
