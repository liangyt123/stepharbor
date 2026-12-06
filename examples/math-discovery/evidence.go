package main

// EvidenceRecord records an exact comparison, not a novelty claim.
type EvidenceRecord struct {
	Round     int
	Key       string
	Status    string
	Candidate *Candidate
	Mismatch  *CoefficientMismatch
}

type CoefficientMismatch struct {
	Degree int
	Left   int64
	Right  int64
}

func recordEvidence(round int, key string, c Candidate, equal bool) EvidenceRecord {
	copyCandidate := Candidate{Left: append([]int64(nil), c.Left...), Right: append([]int64(nil), c.Right...)}
	r := EvidenceRecord{Round: round, Key: key, Status: "accepted", Candidate: &copyCandidate}
	if equal {
		return r
	}
	r.Status = "rejected"
	for i := 0; i < 9; i++ {
		var a, b int64
		if i < len(c.Left) {
			a = c.Left[i]
		}
		if i < len(c.Right) {
			b = c.Right[i]
		}
		if a != b {
			r.Mismatch = &CoefficientMismatch{Degree: i, Left: a, Right: b}
			break
		}
	}
	return r
}
