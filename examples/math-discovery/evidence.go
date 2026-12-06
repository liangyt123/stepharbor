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
	if mismatch, ok := coefficientMismatch(c); ok {
		r.Mismatch = &mismatch
	}
	return r
}

// Compare the same bounded coefficient sequence for verification and evidence.
func coefficientMismatch(c Candidate) (CoefficientMismatch, bool) {
	for i := 0; i < 9; i++ {
		var a, b int64
		if i < len(c.Left) {
			a = c.Left[i]
		}
		if i < len(c.Right) {
			b = c.Right[i]
		}
		if a != b {
			return CoefficientMismatch{Degree: i, Left: a, Right: b}, true
		}
	}
	return CoefficientMismatch{}, false
}

func beginRound(s *State) {
	if s.Seen == nil {
		s.Seen = map[string]bool{}
	}
	s.Accepted, s.Rejected, s.Duplicates, s.Invalid = 0, 0, 0, 0
}

// collectEvidence is shared by fixed and adaptive research. Both use the
// same exact comparison, duplicate accounting and evidence record format.
func collectEvidence(s *State, c Candidate, equal, valid bool) string {
	r := EvidenceRecord{Round: s.Round + 1, Status: "invalid"}
	if !valid {
		s.Invalid++
	} else {
		r.Key = candidateKey(c)
		if s.Seen[r.Key] {
			r.Status = "duplicate"
			s.Duplicates++
		} else {
			s.Seen[r.Key] = true
			r = recordEvidence(r.Round, r.Key, c, equal)
			if equal {
				s.Accepted++
			} else {
				s.Rejected++
			}
		}
	}
	s.Evidence = append(s.Evidence, r)
	return r.Status
}

func finishRound(s *State) {
	s.Round++
	s.History = append(s.History, RoundResult{s.Accepted, s.Rejected, s.Duplicates, s.Invalid})
}
