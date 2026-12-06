package main

import (
	"fmt"

	"stepharbor/src/dag"
)

// DAGNodeReport exposes the actual dependency IDs delivered by BindDAG.
// ResearchNodes remains the domain evidence/lineage projection.
type DAGNodeReport struct {
	ID        string
	DependsOn []string
	Status    dag.Status
}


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

// projectGraph is shared by the research reports. Failed nodes, missing
// values and ambiguous terminal states are never published as a result.
func projectGraph[R any](result dag.Result[R], parents func(R) []string, terminal func(string, R) bool) ([]DAGNodeReport, R, error) {
	var final R
	var topology []DAGNodeReport
	found := false
	for _, n := range result.Nodes {
		v, ok := result.Values[n.ID]
		if n.Status != dag.Succeeded || !ok {
			return nil, final, fmt.Errorf("research node %s %s: %s", n.ID, n.Status, n.Error)
		}
		topology = append(topology, DAGNodeReport{ID: n.ID, DependsOn: parents(v), Status: n.Status})
		if terminal(n.ID, v) {
			if found {
				return nil, final, fmt.Errorf("multiple terminal research states")
			}
			final, found = v, true
		}
	}
	if !found {
		return nil, final, fmt.Errorf("missing terminal research state")
	}
	return topology, final, nil
}
