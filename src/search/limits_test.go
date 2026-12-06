package search

import (
	"context"
	"testing"
)

func TestSharedRoundLimits(t *testing.T) {
	l := Limits{MaxRounds: 3, MaxPerRound: 8, MaxCandidates: 10}
	for _, tc := range []struct {
		round, issued int
		converged     bool
		want          int
		status        Status
	}{
		{0, 0, false, 8, ""},
		{1, 8, false, 2, ""},
		{1, 10, false, 0, CandidateLimit},
		{3, 10, false, 0, RoundLimit},
		{3, 10, true, 0, Converged},
	} {
		if n, status := l.Next(tc.round, tc.issued, tc.converged); n != tc.want || status != tc.status {
			t.Fatalf("next=%d/%s want=%d/%s", n, status, tc.want, tc.status)
		}
	}
	s := Strategy[int, int, int]{Generate: func(context.Context, int, int) ([]int, error) { return []int{1, 2}, nil }}
	if _, err := s.Candidates(context.Background(), 0, 1); err == nil {
		t.Fatal("over-budget generation accepted")
	}
}
