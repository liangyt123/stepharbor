package main

type Report struct {
	Model            string
	Offline          bool
	Feedback         bool
	Rounds           int
	Total            RoundResult
	UniqueCandidates int
	History          []RoundResult
	Evidence         []EvidenceRecord
	DecisionHistory  [][]Decision
	DecisionSources  []string
	ResearchNodes    []ResearchNode
	ResearchParent   string
	SearchStatus     string
	Issued           int

	SharedEvidence  []EvidenceRecord
	MemoryPublished int
	ResearchPlans   []ResearchPlan
	MissingGoals    []string
	ProofCounts     map[string]int
	PriorKnown      int
	NewToSnapshot   int
	GraphNodes      []DAGNodeReport
}

func summarize(s State, model string, offline, feedback bool) Report {
	r := Report{Model: model, Offline: offline, Feedback: feedback, Rounds: s.Round, UniqueCandidates: len(s.Seen), History: s.History, Evidence: s.Evidence, DecisionHistory: s.DecisionHistory, DecisionSources: s.DecisionSources, ResearchNodes: s.ResearchNodes, ResearchParent: s.ResearchParent, SearchStatus: s.SearchStatus, Issued: s.Issued, SharedEvidence: s.SharedEvidence, ResearchPlans: s.ResearchPlans, GraphNodes: s.GraphNodes}
	if len(s.ResearchPlans) > 0 {
		r.MissingGoals = missingGoals(s)
	}
	r.ProofCounts = map[string]int{}
	for _, n := range s.ResearchNodes {
		if n.Proof != nil {
			r.ProofCounts[n.Proof.Status]++
		}
	}
	prior := map[string]bool{}
	for _, e := range s.SharedEvidence {
		if checked, ok := checkedMemoryEvidence(e); ok {
			prior[checked.Key] = true
		}
	}
	seen := map[string]bool{}
	for _, e := range s.Evidence {
		if checked, ok := checkedMemoryEvidence(e); ok && !seen[checked.Key] {
			seen[checked.Key] = true
			if prior[checked.Key] {
				r.PriorKnown++
			} else {
				r.NewToSnapshot++
			}
		}
	}
	for _, h := range s.History {
		r.Total.Accepted += h.Accepted
		r.Total.Rejected += h.Rejected
		r.Total.Duplicates += h.Duplicates
		r.Total.Invalid += h.Invalid
	}
	return r
}
