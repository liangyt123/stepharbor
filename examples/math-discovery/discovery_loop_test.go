package main

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestDiscoveryFeedbackDedupResume(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db := filepath.Join(t.TempDir(), "discover.db")
	p := fixtureAuxiliary()
	propose := func(_ context.Context, history []DiscoveryFinding, round int) (*AuxiliaryProposal, error) {
		switch round {
		case 1:
			return &p, nil
		case 2:
			if len(history) != 1 || history[0].Status != "unproved" {
				t.Errorf("missing first outcome: %+v", history)
			}
			reversed := p
			reversed.Left, reversed.Right = p.Right, p.Left
			return &reversed, nil
		default:
			if len(history) != 2 || history[1].Status != "skipped" {
				t.Errorf("duplicate not skipped: %+v", history)
			}
			next := p
			next.Left, next.Right = "x+0", "x"
			return &next, nil
		}
	}
	check := func(_ context.Context, source, _ string) FormalProof {
		status := "error"
		if source == mustDiscoverySource(t, AuxiliaryProposal{Domain: p.Domain, Left: "x+0", Right: "x", Recipe: p.Recipe, Use: p.Use}) {
			status = "proved"
		}
		return FormalProof{Status: status, Backend: "test-only", Source: source, SourceSHA256: sourceDigest(source)}
	}
	run := func(resume bool) (DiscoveryReport, error) {
		return executeDiscoveryWith(ctx, db, "test", "fixture", "integer identities", 3, false, resume, "mock", propose, check)
	}
	r, err := run(false)
	if err != nil || len(r.Findings) != 3 || r.Findings[0].Status != "unproved" || r.Findings[1].Status != "skipped" || r.Findings[2].Status != "proved" || r.Novelty != "not-assessed" {
		t.Fatalf("report=%+v err=%v", r, err)
	}
	if !reflect.DeepEqual(r.GraphNodes[4].DependsOn, []string{"r02-verify"}) {
		t.Fatal("missing adaptive feedback dependency")
	}
	restored, err := run(true)
	if err != nil || !reflect.DeepEqual(r, restored) {
		t.Fatalf("resume mismatch: %v", err)
	}
}

func mustDiscoverySource(t *testing.T, p AuxiliaryProposal) string {
	t.Helper()
	source, err := auxiliaryProofSource(p)
	if err != nil {
		t.Error(err)
	}
	return source
}

func TestDiscoveryOfflineCannotProve(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	r, err := executeDiscovery(ctx, filepath.Join(t.TempDir(), "offline.db"), "offline", "fixture", "integer identities", 2, true, false, nil)
	if err != nil || len(r.Findings) != 2 {
		t.Fatalf("report=%+v err=%v", r, err)
	}
	for _, finding := range r.Findings {
		if finding.Status != "unproved" || finding.Proof.Backend != "offline-fixture" {
			t.Fatalf("offline claim: %+v", finding)
		}
	}
}
