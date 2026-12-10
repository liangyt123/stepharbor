package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math/bits"
	"slices"
	"time"

	"github.com/liangyt123/stepharbor/plugins/codec/record"
	searchplugin "github.com/liangyt123/stepharbor/plugins/search"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/search"
	"github.com/liangyt123/stepharbor/src/workflow"
)

var teams = [...]string{"workers", "admission", "chunk", "stage"}

const (
	screen = iota
	combine
	confirm
	apply
)

type proposal struct {
	Team   string `json:"team"`
	Recipe recipe `json:"recipe"`
}

type candidate struct {
	Source string `json:"source"`
	Recipe recipe `json:"recipe"`
	Phase  int    `json:"phase"`
}

type result struct {
	Name             string  `json:"workload"`
	Jobs             int     `json:"physical_jobs"`
	Samples          int     `json:"samples"`
	MedianNS         int64   `json:"median_ns"`
	P95NS            int64   `json:"p95_ns"`
	BaselineMedianNS int64   `json:"baseline_median_ns,omitempty"`
	BaselineP95NS    int64   `json:"baseline_p95_ns,omitempty"`
	PairedRatio      float64 `json:"paired_median_ratio,omitempty"`
	Wins             int     `json:"pair_wins,omitempty"`
}

type receipt struct {
	Candidate   candidate `json:"candidate"`
	Results     []result  `json:"results,omitempty"`
	Failure     string    `json:"failure,omitempty"`
	FaultChecks bool      `json:"fault_checks,omitempty"`
}

type board struct {
	Phase     int         `json:"phase"`
	Proposals []proposal  `json:"proposals"`
	Receipts  []receipt   `json:"receipts"`
	TeamLeads []candidate `json:"team_leads,omitempty"`
	Selected  recipe      `json:"selected_recipe"`
	Promoted  bool        `json:"promoted"`
	Done      bool        `json:"done"`
}

type trial struct {
	Candidate candidate
	Receipt   receipt
}

func defaults() []proposal {
	out := make([]proposal, 0, 12)
	for _, value := range []int{2, 8, 12} {
		r := baseline
		r.Workers = value
		out = append(out, proposal{teams[0], r})
	}
	for _, value := range []int{2, 8, 16} {
		r := baseline
		r.Parallel = value
		out = append(out, proposal{teams[1], r})
	}
	for _, value := range []int{2, 4, 8} {
		r := baseline
		r.Chunk = value
		out = append(out, proposal{teams[2], r})
	}
	for _, flags := range [][2]bool{{true, false}, {false, true}, {true, true}} {
		r := baseline
		r.Fuse, r.HeavyFirst = flags[0], flags[1]
		out = append(out, proposal{teams[3], r})
	}
	return out
}

func copyAxis(dst *recipe, axis string, src recipe) {
	switch axis {
	case "workers":
		dst.Workers = src.Workers
	case "admission":
		dst.Parallel = src.Parallel
	case "chunk":
		dst.Chunk = src.Chunk
	case "stage":
		dst.Fuse, dst.HeavyFirst = src.Fuse, src.HeavyFirst
	}
}

func validateProposals(proposals []proposal) error {
	if len(proposals) < 1 || len(proposals) > 12 {
		return errors.New("supply between 1 and 12 proposals")
	}
	counts := make(map[string]int, len(teams))
	seen := make(map[recipe]bool, len(proposals))
	for _, p := range proposals {
		expected := baseline
		copyAxis(&expected, p.Team, p.Recipe)
		if !slices.Contains(teams[:], p.Team) || !p.Recipe.valid() || expected != p.Recipe ||
			p.Recipe == baseline || seen[p.Recipe] || counts[p.Team] >= 3 {
			return fmt.Errorf("invalid or duplicate %s proposal: %+v", p.Team, p.Recipe)
		}
		seen[p.Recipe] = true
		counts[p.Team]++
	}
	return nil
}

func percentile(values []int64, numerator, denominator int) int64 {
	ordered := slices.Clone(values)
	slices.Sort(ordered)
	// Nearest rank. Short screens deliberately treat their slowest sample as P95.
	return ordered[(len(ordered)*numerator+denominator-1)/denominator-1]
}

func measurementPhase(phase int) ([]fixture, int) {
	switch phase {
	case confirm:
		return []fixture{{"uniform-holdout", 48, 81, false}, {"skew-holdout", 56, 303, true}}, 24
	case apply:
		return []fixture{{"uniform-acceptance", 64, 9, false}, {"skew-acceptance", 60, 700, true}}, 32
	default:
		return []fixture{{"uniform-screen", 24, 42, false}, {"skew-screen", 32, 55, true}}, 4
	}
}

func measure(ctx context.Context, c candidate) (out receipt, err error) {
	out.Candidate = c
	run, err := startRunner(ctx, c.Recipe, nil)
	if err != nil {
		return out, err
	}
	defer func() { err = errors.Join(err, closeApp(ctx, run.app)) }()
	var control *runner
	if c.Phase >= confirm {
		control, err = startRunner(ctx, baseline, nil)
		if err != nil {
			return out, err
		}
		defer func() { err = errors.Join(err, closeApp(ctx, control.app)) }()
	}
	fixtures, samples := measurementPhase(c.Phase)
	for _, f := range fixtures {
		row, err := measureFixture(ctx, run, control, c.Recipe, f, samples)
		if err != nil {
			return out, err
		}
		out.Results = append(out.Results, row)
	}
	if c.Phase == apply {
		if err := checkFaults(ctx, c.Recipe); err != nil {
			return out, err
		}
		out.FaultChecks = true
	}
	return out, nil
}

func measureFixture(ctx context.Context, run, control *runner, r recipe, f fixture, samples int) (result, error) {
	nodes, expected := graph(r, f)
	if _, err := run.sample(ctx, nodes, expected); err != nil {
		return result{}, err
	}
	var controlNodes []dag.Node[unit]
	if control != nil {
		controlNodes, _ = graph(baseline, f)
		if _, err := control.sample(ctx, controlNodes, expected); err != nil {
			return result{}, err
		}
	}
	values, controls, pairs := make([]int64, samples), make([]int64, samples), make([]int64, samples)
	var err error
	row := result{Name: f.name, Jobs: len(nodes), Samples: samples}
	for i := range samples {
		if control != nil && i%2 == 0 {
			controls[i], err = control.sample(ctx, controlNodes, expected)
			if err != nil {
				return result{}, err
			}
		}
		values[i], err = run.sample(ctx, nodes, expected)
		if err != nil {
			return result{}, err
		}
		if control != nil {
			if i%2 != 0 {
				controls[i], err = control.sample(ctx, controlNodes, expected)
				if err != nil {
					return result{}, err
				}
			}
			if values[i] < controls[i] {
				row.Wins++
			}
			pairs[i] = int64(1_000_000 * float64(values[i]) / float64(controls[i]))
		}
	}
	row.MedianNS, row.P95NS = percentile(values, 1, 2), percentile(values, 95, 100)
	if control != nil {
		row.BaselineMedianNS, row.BaselineP95NS = percentile(controls, 1, 2), percentile(controls, 95, 100)
		row.PairedRatio = float64(percentile(pairs, 1, 2)) / 1_000_000
	}
	return row, nil
}

func total(r receipt) int64 {
	var duration int64
	for _, row := range r.Results {
		duration += row.MedianNS
	}
	return duration
}

func qualifies(r receipt) bool {
	if r.Failure != "" || len(r.Results) != 2 {
		return false
	}
	for _, row := range r.Results {
		if row.PairedRatio <= 0 || row.PairedRatio > .95 || row.P95NS > row.BaselineP95NS ||
			row.Wins*4 < row.Samples*3 {
			return false
		}
	}
	return r.Candidate.Phase != apply || r.FaultChecks
}

func candidates(s board, limit int) []candidate {
	var out []candidate
	switch s.Phase {
	case screen:
		out = append(out, candidate{Source: "baseline", Recipe: baseline, Phase: screen})
		groups := make([][]proposal, len(teams))
		for _, p := range s.Proposals {
			i := slices.Index(teams[:], p.Team)
			groups[i] = append(groups[i], p)
		}
		searchplugin.Interleave(groups, limit-1, func(p proposal) bool {
			out = append(out, candidate{p.Team, p.Recipe, screen})
			return true
		})
	case combine:
		for mask := 1; mask < 1<<len(s.TeamLeads); mask++ {
			if bits.OnesCount(uint(mask)) < 2 {
				continue
			}
			r := baseline
			for i, lead := range s.TeamLeads {
				if mask&(1<<i) != 0 {
					copyAxis(&r, lead.Source, lead.Recipe)
				}
			}
			out = append(out, candidate{"cross-team", r, combine})
		}
	case confirm:
		var ranked []receipt
		for _, r := range s.Receipts {
			if r.Failure == "" && r.Candidate.Recipe != baseline {
				ranked = append(ranked, r)
			}
		}
		slices.SortStableFunc(ranked, func(a, b receipt) int {
			return cmp.Compare(total(a), total(b))
		})
		// Reserve a finalist for a successful single-axis proposal, so an
		// interaction in a faster-looking combination must win in holdout.
		for _, r := range ranked {
			if r.Candidate.Phase == screen {
				out = append(out, candidate{"best-single", r.Candidate.Recipe, confirm})
				break
			}
		}
		for _, r := range ranked {
			if r.Candidate.Phase == combine {
				out = append(out, candidate{"cross-team-finalist", r.Candidate.Recipe, confirm})
				break
			}
		}
		for _, r := range ranked {
			option := r.Candidate.Recipe
			if r.Candidate.Phase == combine && option.Workers == baseline.Workers &&
				option.Parallel == baseline.Parallel && !hasRecipe(out, option) {
				out = append(out, candidate{"same-budget-finalist", option, confirm})
				break
			}
		}
		for _, r := range ranked {
			if len(out) == 3 {
				break
			}
			if r.Candidate.Phase == combine && !hasRecipe(out, r.Candidate.Recipe) {
				out = append(out, candidate{"cross-team-finalist", r.Candidate.Recipe, confirm})
			}
		}
	case apply:
		if s.Selected != baseline {
			out = append(out, candidate{"acceptance", s.Selected, apply})
		}
	}
	return out[:min(len(out), limit)]
}

func hasRecipe(options []candidate, r recipe) bool {
	return slices.ContainsFunc(options, func(c candidate) bool { return c.Recipe == r })
}

func smallerBudget(a, b recipe) bool {
	if a.Workers != b.Workers {
		return a.Workers < b.Workers
	}
	if a.Parallel != b.Parallel {
		return a.Parallel < b.Parallel
	}
	return a.Chunk < b.Chunk
}

func update(s board, rows []search.Evaluation[trial, receipt]) (board, error) {
	for _, row := range rows {
		r := row.Value
		if row.Failed || row.Cancelled {
			r = receipt{Candidate: row.Candidate.Candidate, Failure: row.Error}
			if r.Failure == "" {
				r.Failure = "evaluation cancelled or failed"
			}
		} else if r.Candidate != row.Candidate.Candidate {
			return s, errors.New("search receipt candidate mismatch")
		}
		s.Receipts = append(s.Receipts, r)
	}

	switch s.Phase {
	case screen:
		if len(s.Receipts) == 0 || s.Receipts[0].Candidate.Recipe != baseline || s.Receipts[0].Failure != "" {
			return s, errors.New("baseline failed")
		}
		for _, team := range teams {
			var best *receipt
			for i := range s.Receipts {
				r := &s.Receipts[i]
				if r.Candidate.Source == team && r.Failure == "" && (best == nil || total(*r) < total(*best)) {
					best = r
				}
			}
			if best != nil {
				s.TeamLeads = append(s.TeamLeads, best.Candidate)
			}
		}
		if len(s.TeamLeads) < 2 {
			s.Phase = combine
		}
	case confirm:
		bestScore := 2.0
		var finalists []receipt
		for _, r := range s.Receipts {
			if r.Candidate.Phase == confirm && qualifies(r) {
				finalists = append(finalists, r)
				bestScore = min(bestScore, r.Results[0].PairedRatio+r.Results[1].PairedRatio)
			}
		}
		if len(finalists) == 0 {
			s.Done = true
		}
		for _, r := range finalists {
			option := r.Candidate.Recipe
			if r.Results[0].PairedRatio+r.Results[1].PairedRatio <= bestScore*1.05 &&
				(s.Selected == baseline || smallerBudget(option, s.Selected)) {
				s.Selected = option
			}
		}
	case apply:
		last := s.Receipts[len(s.Receipts)-1]
		s.Promoted = qualifies(last)
		if !s.Promoted {
			s.Selected = baseline
		}
		s.Done = true
	}
	s.Phase++
	return s, nil
}

func setup() (search.Strategy[board, trial, receipt], *workflow.Plan[trial, receipt], error) {
	plan, err := workflow.Build(workflow.Spec[trial, receipt]{
		Codec: record.RecordOptions{}, Name: "trial", Version: "1", Start: "measure",
		Result: func(t trial) receipt { return t.Receipt },
		Steps: map[string]workflow.Step[trial]{"measure": {Run: func(ctx context.Context, _ workflow.StepContext, t trial) (workflow.Outcome[trial], error) {
			r, err := measure(ctx, t.Candidate)
			if err != nil {
				r.Failure = err.Error()
			}
			t.Receipt = r
			return workflow.Complete(t), nil
		}}},
	})
	strategy := search.Strategy[board, trial, receipt]{
		Generate: func(_ context.Context, s board, limit int) ([]trial, error) {
			options := candidates(s, limit)
			trials := make([]trial, len(options))
			for i, option := range options {
				trials[i].Candidate = option
			}
			return trials, nil
		},
		Update: func(_ context.Context, s board, rows []search.Evaluation[trial, receipt]) (board, error) {
			return update(s, rows)
		},
		Stop: func(s board) bool { return s.Done },
	}
	return strategy, plan, err
}

var limits = search.Limits{MaxRounds: 4, MaxPerRound: 13, MaxCandidates: 28, RoundTimeout: 2 * time.Minute}
