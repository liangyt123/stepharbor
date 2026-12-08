package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func TestReleaseRelation(t *testing.T) {
	for _, c := range []struct{ current, latest, want string }{
		{"v0.9.1", "v0.10.0", "update-available"}, {"v1.0.0", "v0.99.0", "ahead"},
		{"v0.1.0", "v0.1.0", "current"}, {"v0.01.0", "v0.2.0", "unknown"},
		{"v0.0.0-20261208130000-abcdefabcdef", "v0.1.0", "unknown"}, {"dev-123", "v0.1.0", "unknown"},
	} {
		if got := releaseRelation(c.current, c.latest); got != c.want {
			t.Fatal(c, got)
		}
	}
}

func TestReleaseCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache", "release.json")
	now := time.Now().UTC()
	calls := 0
	state := "ok"
	fetch := func(context.Context) (string, string) {
		calls++
		if state == "ok" {
			return "v0.2.0", state
		}
		return "", state
	}
	ctx := context.Background()
	for _, step := range []struct {
		hours             int
		offline, force    bool
		state             string
		wantCalls         int
		wantState, latest string
	}{
		{0, true, false, "ok", 0, "", ""},
		{0, false, false, "ok", 1, "ok", "v0.2.0"},
		{23, false, false, "ok", 1, "ok", "v0.2.0"},
		{24, false, false, "unavailable", 2, "unavailable", "v0.2.0"},
		{24, false, false, "ok", 2, "unavailable", "v0.2.0"},
		{25, true, true, "ok", 2, "unavailable", "v0.2.0"},
		{25, false, false, "ok", 3, "ok", "v0.2.0"},
		{25, false, true, "no-release", 4, "no-release", ""},
	} {
		state = step.state
		got := lookupRelease(ctx, path, now.Add(time.Duration(step.hours)*time.Hour), step.offline, step.force, fetch)
		if calls != step.wantCalls || got.State != step.wantState || got.Latest != step.latest {
			t.Fatal(step, got, calls)
		}
	}
}

func TestFetchRelease(t *testing.T) {
	for _, tc := range []struct {
		status               int
		body, state, version string
	}{
		{200, `{"tag_name":"v0.2.0","draft":false,"prerelease":false}`, "ok", "v0.2.0"},
		{404, `{}`, "no-release", ""},
		{403, `{}`, "unavailable", ""},
		{200, `{"tag_name":"v0.2.0","draft":true}`, "unavailable", ""},
		{200, `{"tag_name":"v0.2.0-rc.1"}`, "unavailable", ""},
	} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "" || r.URL.RawQuery != "" {
				t.Error("unexpected request metadata")
			}
			w.WriteHeader(tc.status)
			fmt.Fprint(w, tc.body)
		}))
		version, state := fetchRelease(context.Background(), s.Client(), s.URL)
		s.Close()
		if state != tc.state || version != tc.version {
			t.Fatal(tc, version, state)
		}
	}
}

func TestNoticePolicy(t *testing.T) {
	if !noticeAllowed([]string{"check"}, false, false, true) {
		t.Fatal("normal interactive command suppressed")
	}
	for _, args := range [][]string{{"check", "--staged"}, {"search", "workflow"}, {"env"}, {"doctor"}, {"call"}, {"audit", "--json"}, {"version", "--offline"}, {"contribute", "status", "pr", "1"}} {
		if noticeAllowed(args, false, false, true) {
			t.Fatal("unexpected automatic network access", args)
		}
	}
	if noticeAllowed([]string{"check"}, true, false, true) || noticeAllowed([]string{"check"}, false, true, true) || noticeAllowed([]string{"check"}, false, false, false) {
		t.Fatal("CI, disabled or noninteractive notice allowed")
	}
}
