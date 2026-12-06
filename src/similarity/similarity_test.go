package similarity

import (
	"math"
	"testing"
)

func TestVectorAndOverlap(t *testing.T) {
	q := PrepareUnitCosine([]float32{3, 4})
	if SquaredNorm([]float32{3, 4}) != 25 {
		t.Fatal("wrong norm")
	}
	if q.Score([]float32{3, 4}) != 1 || q.ScorePrepared([]float32{3, 4}, 25) != 1 {
		t.Fatal("wrong cosine")
	}
	if q.Score([]float32{-3, -4}) != 0 || q.Score(nil) != 0 {
		t.Fatal("wrong opposite or missing score")
	}
	got := MeanTopCosine(q, [][]float32{{3, 4}, {-3, -4}, {3, 4}}, 2)
	if math.Abs(got-1) > 1e-9 || MeanTopCosine(q, nil, 2) != 0 {
		t.Fatalf("wrong mean: %v", got)
	}
	if OverlapCount([]int{1, 2, 2}, []int{2}) != 2 {
		t.Fatal("wrong overlap")
	}
}
