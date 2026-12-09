package main

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/search"
)

func TestTeamsCombineIndependentChanges(t *testing.T) {
	proposals := defaults()
	s := board{Proposals: proposals, Selected: baseline}
	scouts := candidates(s, limits.MaxPerRound)
	if len(scouts) != 13 || scouts[0].Recipe != baseline {
		t.Fatalf("unexpected scout round: %v", scouts)
	}

	rows := make([]search.Evaluation[trial, receipt], len(scouts))
	for i, c := range scouts {
		rows[i] = search.Evaluation[trial, receipt]{
			Candidate: trial{Candidate: c},
			Value:     receipt{Candidate: c, Results: []result{{MedianNS: int64(i + 1)}}},
		}
	}
	s, err := update(s, rows)
	if err != nil {
		t.Fatal(err)
	}
	combinations := candidates(s, limits.MaxPerRound)
	if len(s.TeamLeads) != 4 || len(combinations) != 11 {
		t.Fatalf("got %d leads and %d combinations", len(s.TeamLeads), len(combinations))
	}
	expected := recipe{Workers: 2, Parallel: 2, Chunk: 2, Fuse: true}
	if combinations[len(combinations)-1].Recipe != expected {
		t.Fatalf("got final combination %+v, want %+v", combinations[len(combinations)-1], expected)
	}
	if len(s.Receipts) != len(scouts) {
		t.Fatalf("board recorded %d of %d scouts", len(s.Receipts), len(scouts))
	}
}

func TestPromotionRequiresTailLatencyAndFaultChecks(t *testing.T) {
	row := result{Samples: 32, P95NS: 100, BaselineP95NS: 100, PairedRatio: .8, Wins: 30}
	option := candidate{Recipe: recipe{Workers: 8, Parallel: 4, Chunk: 8, Fuse: true}, Phase: apply}
	r := receipt{Candidate: option, Results: []result{row, row}, FaultChecks: true}
	if !qualifies(r) {
		t.Fatal("passed measurement was rejected")
	}
	r.Results[1].P95NS++
	s := board{Phase: apply, Selected: option.Recipe}
	s, err := update(s, []search.Evaluation[trial, receipt]{{Candidate: trial{Candidate: option}, Value: r}})
	if err != nil || s.Promoted || s.Selected != baseline || !s.Done {
		t.Fatalf("tail latency regression was not rolled back: %+v, %v", s, err)
	}
	r.Results[1] = row
	r.FaultChecks = false
	if qualifies(r) {
		t.Fatal("missing fault checks were accepted")
	}
}

func TestValidatedProposalCanChangeOnlyItsOwnAxis(t *testing.T) {
	option := defaults()[0]
	if err := validateProposals([]proposal{option}); err != nil {
		t.Fatal(err)
	}
	if err := validateProposals([]proposal{option, option}); err == nil {
		t.Fatal("duplicate proposal was accepted")
	}
	option.Recipe.Chunk = 2
	if err := validateProposals([]proposal{option}); err == nil {
		t.Fatal("workers team changed the chunk size")
	}
}

func TestHoldoutPrefersSmallerBudgetWithinFivePercent(t *testing.T) {
	makeRow := func(workers int, ratio float64) search.Evaluation[trial, receipt] {
		c := candidate{Recipe: recipe{Workers: workers, Parallel: 4, Chunk: 8, Fuse: true}, Phase: confirm}
		r := result{Samples: 24, Wins: 24, P95NS: 100, BaselineP95NS: 101, PairedRatio: ratio}
		return search.Evaluation[trial, receipt]{
			Candidate: trial{Candidate: c},
			Value:     receipt{Candidate: c, Results: []result{r, r}},
		}
	}
	s, err := update(board{Phase: confirm, Selected: baseline}, []search.Evaluation[trial, receipt]{
		makeRow(12, .1), makeRow(4, .104), makeRow(2, .106),
	})
	if err != nil || s.Selected.Workers != 4 {
		t.Fatalf("selected %+v, err=%v", s.Selected, err)
	}
}

func TestCombinedRecipeExecutesExactResultsAndHandlesFaults(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r := recipe{Workers: 4, Parallel: 4, Chunk: 8, Fuse: true, HeavyFirst: true}
	f := fixture{width: 49, seed: 7, skew: true}
	nodes, want := graph(r, f)
	_, original := graph(baseline, f)
	if !slices.Equal(want, original) {
		t.Fatal("recipe changed the expected logical result")
	}
	run, err := startRunner(ctx, r, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := run.sample(ctx, nodes, original); err != nil {
		t.Error(err)
	}
	if err := closeApp(ctx, run.app); err != nil {
		t.Fatal(err)
	}
	if err := checkFaults(ctx, r); err != nil {
		t.Fatal(err)
	}
}
