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
}

func summarize(s State, model string, offline, feedback bool) Report {
	r := Report{Model: model, Offline: offline, Feedback: feedback, Rounds: s.Round, UniqueCandidates: len(s.Seen), History: s.History, Evidence: s.Evidence, DecisionHistory: s.DecisionHistory, DecisionSources: s.DecisionSources, ResearchNodes: s.ResearchNodes, ResearchParent: s.ResearchParent, SearchStatus: s.SearchStatus, Issued: s.Issued, SharedEvidence: s.SharedEvidence, ResearchPlans: s.ResearchPlans}
	if len(s.ResearchPlans) > 0 {
		r.MissingGoals = missingGoals(s)
	}
	for _, h := range s.History {
		r.Total.Accepted += h.Accepted
		r.Total.Rejected += h.Rejected
		r.Total.Duplicates += h.Duplicates
		r.Total.Invalid += h.Invalid
	}
	return r
}
