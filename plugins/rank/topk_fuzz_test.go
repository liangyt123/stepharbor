package rank

import (
	"slices"
	"testing"
)

func FuzzTopKMatchesFullSort(f *testing.F) {
	f.Add([]byte{4, 2, 7, 4, 255, 0}, 3, true)
	f.Add([]byte{}, 0, false)
	f.Add([]byte{2, 2, 1}, -4, false)
	f.Fuzz(func(t *testing.T, values []byte, k int, descending bool) {
		if len(values) > 256 {
			t.Skip()
		}
		better := func(a, b byte) bool {
			if descending {
				return a > b
			}
			return a < b
		}
		want := slices.Clone(values)
		slices.Sort(want)
		if descending {
			slices.Reverse(want)
		}
		limit := min(max(k, 0), len(values))
		want = want[:limit]
		if got := TopK(slices.Clone(values), k, better); !slices.Equal(got, want) {
			t.Fatalf("TopK = %v, want %v", got, want)
		}
		var streamed []byte
		for _, item := range values {
			streamed = InsertTopK(streamed, item, k, better)
		}
		if !slices.Equal(streamed, want) {
			t.Fatalf("InsertTopK = %v, want %v", streamed, want)
		}
	})
}
