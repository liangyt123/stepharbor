package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDualProofVerdicts(t *testing.T) {
	for _, want := range []string{"proved", "refuted", "unknown", "conflict"} {
		t.Run(want, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			c := Config{Statement: "∀ n : ℕ, n = n", DB: filepath.Join(t.TempDir(), "dual.db"), ID: "dual", Rounds: 1, Budget: 2, Workers: 2}
			ask := func(context.Context, string) (modelReply, error) {
				return modelReply{Paths: []string{"g:intro/simp", "g:intro/ring"}}, nil
			}
			check := func(_ context.Context, c Candidate) (Receipt, error) {
				src, err := source(c)
				status := "unproved"
				if want == "conflict" || want == "proved" && c.Target == "g" || want == "refuted" && c.Target == "not" {
					status = "proved"
				}
				return Receipt{Status: status, Source: src, SourceSHA256: digest(src)}, err
			}
			result, err := run(ctx, c, "mock", ask, check)
			if want == "conflict" {
				if err == nil {
					_, err = final(result)
				}
				if err == nil {
					t.Fatal("contradiction accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			s, err := final(result)
			if err != nil || len(s.Findings) != 2 {
				t.Fatalf("%+v %v", s, err)
			}
			if s.Findings[0].Candidate.Target == s.Findings[1].Candidate.Target {
				t.Fatal("one polarity starved")
			}
			if want == "unknown" {
				if s.Status == "proved" || s.Status == "refuted" {
					t.Fatalf("false verdict: %s", s.Status)
				}
			} else if s.Status != want {
				t.Fatalf("got %s want %s", s.Status, want)
			}
			c.Resume = true
			resumed, err := run(ctx, c, "mock", ask, func(context.Context, Candidate) (Receipt, error) { return Receipt{}, fmt.Errorf("resume reexecuted") })
			if err != nil {
				t.Fatal(err)
			}
			if _, err = final(resumed); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDualProofFixedTemplates(t *testing.T) {
	p := "∀ n : ℕ, n + 1 = n"
	for _, path := range []string{"witness-zero", "witness-one", "neg-omega", "copilot", "induct-simp", "cases-simp"} {
		src, err := source(Candidate{Statement: negation(p), Target: "not", Path: path})
		if err != nil || !strings.Contains(src, "theorem research_goal : ("+negation(p)+") := by") {
			t.Fatalf("%s: %v", src, err)
		}
		if path == "copilot" && (!strings.HasPrefix(src, "import LeanCopilot\n") || !strings.Contains(src, "search_proof")) {
			t.Fatal("Copilot not included")
		}
	}
	if _, err := source(Candidate{Statement: p, Path: "witness-zero/sorry"}); err == nil {
		t.Fatal("arbitrary tactic accepted")
	}
}
