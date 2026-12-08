package main

import (
	"context"
	"fmt"
	"time"

	"github.com/liangyt123/stepharbor/plugins/lean"
	policy "github.com/liangyt123/stepharbor/plugins/search"
)

func missingCoverage(s *State) []string {
	covered := map[string]bool{}
	for _, f := range s.Findings {
		if f.Receipt.Polynomial != nil {
			covered[f.Receipt.Polynomial.Goal] = true
		}
	}
	var out []string
	for _, g := range coverage {
		if !covered[g] {
			out = append(out, g)
		}
	}
	return out
}

func polynomialCandidates(ctx context.Context, c Config, s *State, limit int, ask proposer) ([]Candidate, error) {
	goals := coverage
	if c.Benchmark == "coverage" {
		goals = missingCoverage(s)
	}
	if len(goals) == 0 {
		return nil, nil
	}
	decision := BenchmarkDecision{Round: s.Round + 1, Width: limit, Source: "coverage-rules", Ranking: "rules"}
	if c.Benchmark == "coverage" && c.JevURL != "" {
		goal, width, probability, err := chooseCoverage(ctx, c.JevURL, goals, limit)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			decision.Source = "coverage-rules-fallback"
		} else {
			goals, limit = []string{goal}, width
			decision.Source, decision.Goal, decision.Width, decision.Probability = "jevany", goal, width, probability
		}
	}
	var proposals []Polynomial
	if c.Offline {
		for i := 0; i < limit; i++ {
			proposals = append(proposals, polynomialFixture(goals[i%len(goals)], s.Round*3+i))
		}
	} else {
		reply, err := ask(ctx, fmt.Sprintf("Generate at most %d pairs of public integer polynomials as JSON {Polynomials:[{Left:[...],Right:[...]}]}. Coefficients ascending degree 0..8, -1000..1000. Aim at these exact comparison categories: %v. No executable code. Previous outcomes: %s", limit, goals, feedback(s)+vectorFeedback(s.SharedEvidence)))
		if err != nil {
			return nil, err
		}
		proposals = reply.Polynomials
	}
	seen := policy.Keys[string]{}
	for _, f := range s.Findings {
		if p := f.Candidate.Polynomial; p != nil {
			seen[polynomialKey(*p)] = true
		}
	}
	var out []Candidate
	for _, p := range proposals[:min(len(proposals), 32)] {
		if _, err := inspectPolynomial(p); err != nil || !seen.Admit(polynomialKey(p)) {
			continue
		}
		copy := p
		out = append(out, Candidate{Polynomial: &copy})
		if len(out) == limit {
			break
		}
	}
	if c.Rank && len(out) > 1 {
		ordered, err := orderPolynomials(ctx, ask, out)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			decision.Ranking = "rules-fallback"
		} else {
			out, decision.Ranking = ordered, "ollama"
		}
	}
	s.Decisions = append(s.Decisions, decision)
	return out, nil
}
func verifyPolynomial(ctx context.Context, p Polynomial, project *lean.Project, offline bool, copilot ...bool) (Receipt, error) {
	checked, err := inspectPolynomial(p)
	if err != nil {
		return Receipt{}, err
	}
	src, err := polynomialSource(p)
	if err != nil {
		return Receipt{}, err
	}
	r := Receipt{Status: "unequal", Source: src, SourceSHA256: digest(src), Polynomial: &checked, FormalStatus: "unverified"}
	if checked.Equal {
		r.Status = "equal"
	}
	if !offline && project != nil {
		if len(copilot) > 0 && copilot[0] {
			attempt, err := copilotCheck(ctx, project, src)
			if err != nil {
				return r, err
			}
			r.Search = &attempt
			if attempt.Status == "proved" {
				r.FormalStatus = "proved"
				r.Source = attempt.Source
				r.SourceSHA256 = attempt.SourceSHA256
				r.Diagnostic = attempt.Diagnostic
				return r, nil
			}
		}
		raw, err := leanCheck(ctx, project, src, 60*time.Second)
		if ctx.Err() != nil {
			return r, ctx.Err()
		}
		r.FormalStatus = "unproved"
		r.Diagnostic = string(raw[:min(len(raw), 2048)])
		if err == nil && allowedAxioms(string(raw)) {
			r.FormalStatus = "proved"
		}
	}
	return r, nil
}
