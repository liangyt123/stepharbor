package search

import (
	"reflect"
	"testing"
)

func TestBeamStableAndExploration(t *testing.T) {
	branches := []Branch[string]{
		{Value: "a", Score: 10, Visits: 4},
		{Value: "b", Score: 9, Visits: 3},
		{Value: "c", Score: 9, Visits: 3},
		{Value: "d", Score: 1, Visits: 0},
	}
	before := append([]Branch[string](nil), branches...)
	if got := Beam(branches, BeamConfig{Min: 2, Max: 3}); !reflect.DeepEqual(got, []string{"a", "b", "d"}) {
		t.Fatalf("beam=%v", got)
	}
	if !reflect.DeepEqual(before, branches) {
		t.Fatal("input mutated")
	}
	if got := Beam(branches, BeamConfig{Min: 2, Max: 4, Widen: true}); !reflect.DeepEqual(got, []string{"a", "b", "c", "d"}) {
		t.Fatalf("widened beam=%v", got)
	}
	if got := Beam(branches, BeamConfig{Min: 3, Max: 2}); got != nil {
		t.Fatalf("invalid beam=%v", got)
	}
}

func TestInterleaveAcceptedBudget(t *testing.T) {
	groups := [][]int{{1, 2, 3, 4}, {1, 5}, nil, {6, 7}}
	var got []int
	seen := map[int]bool{}
	deferred := Interleave(groups, 4, func(n int) bool {
		if seen[n] {
			return false
		}
		seen[n] = true
		got = append(got, n)
		return true
	})
	if !reflect.DeepEqual(got, []int{1, 6, 2, 5}) || deferred != 3 {
		t.Fatalf("accepted=%v deferred=%d", got, deferred)
	}
	if got := Interleave(groups, 0, func(int) bool { t.Fatal("callback invoked"); return true }); got != 8 {
		t.Fatalf("deferred=%d", got)
	}
}
