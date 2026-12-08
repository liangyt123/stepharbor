package matching

import "github.com/liangyt123/stepharbor/src/similarity"

// UnitCosine is the core prepared cosine scorer.
type UnitCosine = similarity.UnitCosine

// SquaredNorm delegates to the shared mathematical primitive.
func SquaredNorm(vector []float32) float64 {
	return similarity.SquaredNorm(vector)
}

// PrepareUnitCosine delegates to the shared mathematical primitive.
func PrepareUnitCosine(vector []float32) UnitCosine {
	return similarity.PrepareUnitCosine(vector)
}
