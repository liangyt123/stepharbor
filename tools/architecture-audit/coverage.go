package main

import "sort"

type ReasonCount struct {
	Reason string
	Count  int
}

type GraphCoverage struct {
	ActiveFiles       int
	GeneratedFiles    int
	TypedFiles        int
	UntypedFiles      int
	StaticSites       int
	DynamicSites      int
	SSAMatchedSites   int
	SSAEnrichedSites  int
	SSATruncatedSites int
	UnresolvedReasons []ReasonCount
}

// Keep coverage distinct from accuracy: resolving a site is not proof that
// all its runtime targets have been found.
func summarizeCoverage(graph FunctionGraph) GraphCoverage {
	c := graph.Coverage
	c.UntypedFiles = len(graph.UntypedFiles)
	c.StaticSites = graph.Stats.ResolvedCalls + graph.Stats.ExternalCalls +
		graph.Stats.BuiltinCalls + graph.Stats.Conversions
	c.DynamicSites = 0
	c.SSAMatchedSites = 0
	c.SSAEnrichedSites = 0
	c.SSATruncatedSites = 0
	c.UnresolvedReasons = nil
	reasons := map[string]int{}
	for _, site := range graph.Unresolved {
		reasons[site.Reason]++
		if site.Reason == "indirect function value" || site.Reason == "dynamic interface dispatch" {
			c.DynamicSites++
		}
		if site.SSAMatched {
			c.SSAMatchedSites++
		}
		if site.SSATruncated {
			c.SSATruncatedSites++
		}
		if len(site.FlowTargets) > 0 {
			c.SSAEnrichedSites++
		}
	}
	for reason, count := range reasons {
		c.UnresolvedReasons = append(c.UnresolvedReasons, ReasonCount{Reason: reason, Count: count})
	}
	sort.Slice(c.UnresolvedReasons, func(i, j int) bool {
		return c.UnresolvedReasons[i].Reason < c.UnresolvedReasons[j].Reason
	})
	return c
}
