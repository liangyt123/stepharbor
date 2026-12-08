package main

import "testing"

func TestReleaseVersion(t *testing.T) {
	previous := releaseVersion
	t.Cleanup(func() { releaseVersion = previous })
	releaseVersion = "v0.1.0"
	if got := buildVersion(); got != releaseVersion {
		t.Fatalf("release version = %q, want %q", got, releaseVersion)
	}
	releaseVersion = ""
	if got := buildVersion(); got == "" {
		t.Fatal("empty fallback version")
	}
}
