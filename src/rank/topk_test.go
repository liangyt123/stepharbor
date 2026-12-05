package rank

import (
	"math/rand"
	"testing"
)

type candidate struct {
	id    int
	score int
}

func better(a, b candidate) bool {
	if a.score == b.score {
		return a.id < b.id
	}
	return a.score > b.score
}

func TestStreamingMatchesSort(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for n := 0; n < 100; n++ {
		values := make([]candidate, n)
		for i := range values {
			values[i] = candidate{id: i, score: rng.Intn(8)}
		}
		for k := 0; k <= 8; k++ {
			expected := TopK(append([]candidate(nil), values...), k, better)
			got := make([]candidate, 0, k)
			for _, value := range values {
				got = InsertTopK(got, value, k, better)
			}
			if len(got) != len(expected) {
				t.Fatalf("length n=%d k=%d", n, k)
			}
			for i := range got {
				if got[i] != expected[i] {
					t.Fatalf("n=%d k=%d got=%v want=%v", n, k, got, expected)
				}
			}
		}
	}
}

func TestTopKBoundsAndTie(t *testing.T) {
	values := []candidate{{3, 5}, {2, 5}, {1, 4}}
	got := TopK(values, 2, better)
	if len(got) != 2 || got[0].id != 2 || got[1].id != 3 {
		t.Fatalf("tie: %v", got)
	}
	if len(TopK(values, -1, better)) != 0 || len(TopK(values, 9, better)) != 3 {
		t.Fatal("bounds")
	}
}

func BenchmarkInsertTop3(b *testing.B) {
	var buffer [3]candidate
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		top := buffer[:0]
		for j := 0; j < 10; j++ {
			top = InsertTopK(top, candidate{id: j, score: j % 4}, 3, better)
		}
		if len(top) != 3 {
			b.Fatal(top)
		}
	}
}
