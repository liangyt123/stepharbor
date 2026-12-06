// Package similarity provides reusable vector and collection scoring primitives.
package similarity

import "math"

// UnitCosine scores vectors using cosine similarity scaled to [0, 1].
// The query vector is borrowed and must remain immutable while in use.
type UnitCosine struct {
	vector []float32
	norm   float64
}

// SquaredNorm returns the squared Euclidean norm.
func SquaredNorm(vector []float32) float64 {
	var norm float64
	for _, x := range vector {
		u := float64(x)
		norm += u * u
	}
	return norm
}

// PrepareUnitCosine caches the norm of an immutable query vector.
func PrepareUnitCosine(vector []float32) UnitCosine {
	return UnitCosine{vector: vector, norm: SquaredNorm(vector)}
}

// ScorePrepared uses a cached candidate norm. A zero norm falls back to Score.
func (q UnitCosine) ScorePrepared(b []float32, normSquared float64) float64 {
	if normSquared == 0 {
		return q.Score(b)
	}
	if len(q.vector) == 0 || len(q.vector) != len(b) {
		return 0
	}
	var dot float64
	for i, x := range q.vector {
		dot += float64(x) * float64(b[i])
	}
	if q.norm == 0 || math.IsNaN(dot) || math.IsInf(dot, 0) {
		return 0
	}
	return (1 + math.Max(-1, math.Min(1, dot/math.Sqrt(q.norm*normSquared)))) / 2
}

// Score calculates the candidate norm as part of scoring.
func (q UnitCosine) Score(b []float32) float64 {
	if len(q.vector) == 0 || len(q.vector) != len(b) {
		return 0
	}
	var dot, bb float64
	for i, x := range q.vector {
		u, v := float64(x), float64(b[i])
		dot += u * v
		bb += v * v
	}
	if q.norm == 0 || bb == 0 || math.IsNaN(dot) || math.IsInf(dot, 0) {
		return 0
	}
	return (1 + math.Max(-1, math.Min(1, dot/math.Sqrt(q.norm*bb)))) / 2
}
