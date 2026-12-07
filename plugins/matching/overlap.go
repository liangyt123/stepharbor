package matching

import "github.com/liangyt123/stepharbor/src/similarity"

// OverlapCount delegates to the shared collection scoring primitive.
func OverlapCount[T comparable](a, b []T) int {
	return similarity.OverlapCount(a, b)
}

// MeanTopCosine delegates to the shared vector scoring primitive.
func MeanTopCosine(query UnitCosine, vectors [][]float32, k int) float64 {
	return similarity.MeanTopCosine(query, vectors, k)
}
