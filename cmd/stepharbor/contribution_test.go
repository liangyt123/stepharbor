package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func validProposal() proposal {
	return proposal{Schema: 1, Kind: "rule", Title: "Check optional dependencies", FrameworkVersion: "v0.1.0", ClosestContract: "Skill dependency rule", Gap: "An unused driver is imported", ReuseCase: "Independent memory consumer", Ownership: "Storage plugin", Disposition: "fix", Reproduction: "Use a synthetic consumer", Acceptance: "CGO-disabled build and dependency closure"}
}

func TestContributionReview(t *testing.T) {
	p := validProposal()
	if err := p.validate(); err != nil {
		t.Fatal(err)
	}
	if err := reviewProposal(p, p.digest()); err != nil {
		t.Fatal(err)
	}
	old := p.digest()
	p.Gap += " changed"
	if reviewProposal(p, old) == nil {
		t.Fatal("changed content accepted with stale review")
	}
	p.Title = "bad\nheadline"
	if p.validate() == nil {
		t.Fatal("invalid title accepted")
	}
}

func TestContributionFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "proposal.json")
	if err := contribution(context.Background(), []string{"harvest", path}); err != nil {
		t.Fatal(err)
	}
	if err := contribution(context.Background(), []string{"contribute", "init", path}); err == nil {
		t.Fatal("overwrote proposal")
	}
	p, err := loadProposal(path)
	if err != nil || p.validate() == nil {
		t.Fatal("blank proposal should need completion", err)
	}
	data, err := json.Marshal(validProposal())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	p, err = loadProposal(path)
	if err != nil || p.validate() != nil {
		t.Fatal(p, err)
	}
	if err := contribution(context.Background(), []string{"contribute", "issue", path, "--reviewed", "wrong"}); err == nil {
		t.Fatal("unreviewed issue accepted")
	}
}

func TestContributionRejectsInvalidFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "proposal.json")
	for _, raw := range []string{`{"unknown":true}`, `{} {}`, strings.Repeat("x", contributionLimit+1)} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadProposal(path); err == nil {
			t.Fatal("invalid proposal accepted")
		}
	}
}
