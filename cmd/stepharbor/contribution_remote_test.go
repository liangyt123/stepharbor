package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestContributionRemoteReview(t *testing.T) {
	root := contributionTestRepo(t)
	contributionTestCWD(t, root)
	path := filepath.Join(t.TempDir(), "proposal.json")
	raw, err := json.Marshal(validProposal())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	sha := strings.Repeat("a", 40)
	posts := 0
	publicFork := true
	call := func(_ context.Context, method, endpoint string, payload []byte, filter string) ([]byte, error) {
		if method == "GET" {
			if endpoint == "repos/example/stepharbor" {
				if publicFork {
					return []byte("true"), nil
				}
				return []byte("false"), nil
			}
			if endpoint != "repos/example/stepharbor/branches/feat%2Fgeneric" || payload != nil || filter != ".commit.sha" {
				t.Fatalf("unexpected lookup %s", endpoint)
			}
			return []byte(sha), nil
		}
		posts++
		var req prRequest
		if method != "POST" || endpoint != "repos/"+upstream+"/pulls" || json.Unmarshal(payload, &req) != nil || req.Head != "example:feat/generic" || req.Base != "main" || !req.Draft || req.Body != validProposal().body() {
			t.Fatalf("unexpected submission %s %s %s", method, endpoint, payload)
		}
		return []byte("https://github.com/" + upstream + "/pull/1"), nil
	}
	var out bytes.Buffer
	ctx := context.Background()
	if err := contributionRemote(ctx, []string{"pr-preview", path, "example:feat/generic"}, call, &out); err != nil {
		t.Fatal(err)
	}
	req := prRequest{Title: validProposal().Title, Body: validProposal().body(), Head: "example:feat/generic", Base: "main", Draft: true}
	digest, _, err := prDigest(req, sha)
	if err != nil || !strings.Contains(out.String(), digest) || posts != 0 {
		t.Fatal(out.String(), err)
	}
	args := []string{"pr", path, "example:feat/generic", "--reviewed", digest}
	if err := contributionRemote(ctx, args, call, &out); err == nil || posts != 0 {
		t.Fatal("default policy allowed PR")
	}
	contributionGit(t, root, "config", "--local", "--add", "stepharbor.contributionAllow", "rule")
	sha = strings.Repeat("b", 40)
	if err := contributionRemote(ctx, args, call, &out); err == nil || posts != 0 {
		t.Fatal("stale head accepted")
	}
	sha = strings.Repeat("a", 40)
	publicFork = false
	if err := contributionRemote(ctx, args, call, &out); err == nil || posts != 0 {
		t.Fatal("nonpublic or unrelated repository accepted")
	}
	publicFork = true
	if err := contributionRemote(ctx, args, call, &out); err != nil || posts != 1 {
		t.Fatal(err, posts)
	}
}

func TestContributionRemoteStatus(t *testing.T) {
	calls := 0
	call := func(_ context.Context, method, endpoint string, payload []byte, filter string) ([]byte, error) {
		calls++
		if method != "GET" || endpoint != "repos/"+upstream+"/pulls/45" || payload != nil {
			t.Fatal(method, endpoint)
		}
		return []byte(`{"number":45,"state":"open"}`), nil
	}
	var out bytes.Buffer
	if err := contributionRemote(context.Background(), []string{"status", "pr", "45"}, call, &out); err != nil || !strings.Contains(out.String(), `"number":45`) {
		t.Fatal(err, out.String())
	}
	for _, id := range []string{"0", "-1", "../45", "01"} {
		if err := contributionRemote(context.Background(), []string{"status", "pr", id}, call, &out); err == nil {
			t.Fatal(id)
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}

func TestContributionRejectsInvalidHeads(t *testing.T) {
	for _, head := range []string{"main", "-owner:branch", "owner:../branch", "owner:feat//x", "owner:branch.lock", "owner:branch%2fother", "liangyt123:main"} {
		if _, _, err := parseHead(head); err == nil {
			t.Fatal(head)
		}
	}
}
