package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/search"
)

func TestExpansionRequiresMatchingAcceptedRecipe(t *testing.T) {
	seed := recipe{Workers: 4, Parallel: 4, Chunk: 8, Fuse: true}
	row := result{Samples: 32, Wins: 32, P95NS: 1, BaselineP95NS: 2, PairedRatio: .5}
	p := report{
		Baseline: baseline,
		Status:   search.Converged,
		Board: board{Selected: seed, Promoted: true, Receipts: []receipt{{
			Candidate: candidate{Phase: apply, Recipe: seed},
			Results:   []result{row, row}, FaultChecks: true,
		}}},
	}
	file := filepath.Join(t.TempDir(), "receipt.json")
	write := func(report report) {
		t.Helper()
		raw, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(p)
	got, err := loadPromotedRecipe(file)
	if got != seed || err != nil {
		t.Fatalf("seed = %+v, err = %v", got, err)
	}
	p.Board.Selected.Chunk = 4
	write(p)
	if _, err := loadPromotedRecipe(file); err == nil {
		t.Fatal("accepted a selection without a matching acceptance receipt")
	}
	p.Board.Selected = seed
	p.Board.Receipts[0].FaultChecks = false
	write(p)
	if _, err := loadPromotedRecipe(file); err == nil {
		t.Fatal("accepted a receipt without fault checks")
	}
}

func TestCheckpointContractRejectsFlattening(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	grouped := recipe{Workers: 4, Parallel: 4, Chunk: 8, Fuse: true}
	got, err := checkCheckpointContract(ctx, grouped)
	if err != nil {
		t.Fatal(err)
	}
	if got.Compatible || got.Required != 32 || got.Available != 0 || got.RetainedRecipe != baseline {
		t.Fatalf("checkpoint evidence: %+v", got)
	}
}

func TestConcurrentWavesAndIndependentGraphDomains(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r := recipe{Workers: 4, Parallel: 4, Chunk: 8, Fuse: true}
	budget := localBudget
	budget.NetworkSlots = 4
	if err := verifyDomainIsolation(ctx, r, budget); err != nil {
		t.Fatal(err)
	}
	scope := expansionScope{fixture: fixture{"small-wave", 16, 81, true}, graphs: 8, samples: 2, heavyWidth: 24}
	trial, err := compareExpansion(ctx, scope,
		layout{Recipe: r, Domains: 1}, layout{Recipe: r, Domains: 2, Routing: groupHeavy}, budget)
	if err != nil {
		t.Fatal(err)
	}
	if trial.Control.Domains != 1 || trial.Candidate.Domains != 2 || trial.PairedRatio <= 0 ||
		trial.Before.JobsPerGraph != 3 || trial.After.JobsPerGraph != 3 || trial.After.MaxJobs != 4 {
		t.Fatalf("unexpected wave evidence: %+v", trial)
	}
}

func TestLogicalWidthCanFitAfterCoarsening(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r := recipe{Workers: 4, Parallel: 4, Chunk: 8, Fuse: true}
	evidence, err := checkGraphLimit(ctx, r, fixture{width: 336, seed: 24})
	if err != nil || !evidence.OriginalRejected || !evidence.RewrittenChecked ||
		evidence.OriginalJobs != 1009 || evidence.RewrittenJobs != 43 {
		t.Fatalf("graph limit evidence: %+v, err=%v", evidence, err)
	}
}
