package similarity

import "github.com/liangyt123/stepharbor/src/rank"

// OverlapCount returns the number of values in a also present in b.
func OverlapCount[T comparable](a, b []T) int {
	count := 0
	for _, value := range a {
		for _, candidate := range b {
			if value == candidate {
				count++
				break
			}
		}
	}
	return count
}

// MeanTopCosine returns the mean of the strongest k similarities. It keeps
// only k scores while scanning, so callers can refine vectors without sorting
// or retaining a score for every memory item.
func MeanTopCosine(query UnitCosine, vectors [][]float32, k int) float64 {
	if k <= 0 || len(vectors) == 0 {
		return 0
	}
	best := make([]float64, 0, min(k, len(vectors)))
	for _, vector := range vectors {
		best = rank.InsertTopK(best, query.Score(vector), k, func(a, b float64) bool { return a > b })
	}
	var sum float64
	for _, score := range best {
		sum += score
	}
	return sum / float64(len(best))
}
