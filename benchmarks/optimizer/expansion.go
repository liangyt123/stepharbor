package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/scheduler"
	"github.com/liangyt123/stepharbor/src/search"
)

type layout struct {
	Recipe  recipe `json:"recipe"`
	Domains int    `json:"transaction_domains"`
	Routing string `json:"routing,omitempty"`
}

const (
	groupHeavy = "group-heavy-graphs"
	pinDomain  = "pin-to-one-domain"
)

type workloadResult struct {
	JobsPerGraph int   `json:"jobs_per_graph"`
	MaxJobs      int   `json:"max_jobs_per_graph,omitempty"`
	MedianWaveNS int64 `json:"median_wave_ns"`
	GraphP95NS   int64 `json:"graph_p95_ns"`
}

type expansionTrial struct {
	Name        string                   `json:"name"`
	Items       int                      `json:"items_per_graph"`
	HeavyItems  int                      `json:"items_per_heavy_graph,omitempty"`
	Graphs      int                      `json:"concurrent_graphs"`
	Samples     int                      `json:"paired_waves"`
	Budget      scheduler.ResourceConfig `json:"aggregate_budget"`
	Control     layout                   `json:"control_layout"`
	Candidate   layout                   `json:"candidate_layout"`
	Before      workloadResult           `json:"control"`
	After       workloadResult           `json:"candidate"`
	PairedRatio float64                  `json:"paired_median_wave_ratio"`
	Wins        int                      `json:"candidate_wave_wins"`
	Qualified   bool                     `json:"qualified"`
}

type checkpointEvidence struct {
	Required       int    `json:"required_intermediate_results"`
	Available      int    `json:"available_after_rewrite"`
	Compatible     bool   `json:"compatible"`
	RetainedRecipe recipe `json:"retained_recipe"`
	RetainedP95NS  int64  `json:"retained_graph_p95_ns"`
}

type graphLimitEvidence struct {
	Items            int   `json:"logical_items"`
	Limit            int   `json:"physical_node_limit"`
	OriginalJobs     int   `json:"original_jobs"`
	RewrittenJobs    int   `json:"rewritten_jobs"`
	OriginalRejected bool  `json:"original_graph_rejected"`
	RewrittenChecked bool  `json:"rewritten_output_verified"`
	ElapsedNS        int64 `json:"elapsed_ns,omitempty"`
}

type expansionReport struct {
	SourceRecipe    recipe              `json:"source_recipe"`
	AppliedRecipe   recipe              `json:"applied_recipe"`
	Trials          []expansionTrial    `json:"trials"`
	Checkpoint      checkpointEvidence  `json:"checkpoint_contract"`
	GraphLimit      *graphLimitEvidence `json:"graph_limit,omitempty"`
	DomainIsolation bool                `json:"domain_isolation_verified,omitempty"`
	ElapsedNS       int64               `json:"elapsed_ns"`
}

func checkGraphLimit(ctx context.Context, r recipe, f fixture) (out graphLimitEvidence, err error) {
	original, _ := graph(baseline, f)
	rewritten, expected := graph(r, f)
	out = graphLimitEvidence{
		Items: f.width, Limit: maxGraphJobs, OriginalJobs: len(original), RewrittenJobs: len(rewritten),
	}
	control, err := startRunner(ctx, baseline, nil)
	if err != nil {
		return out, err
	}
	defer func() { err = errors.Join(err, closeApp(ctx, control.app)) }()
	if err := control.handle.Submit(ctx, "oversize", original); err == nil {
		return out, errors.New("the original graph unexpectedly passed the node limit")
	}
	if _, err := control.handle.Snapshot(ctx, "oversize"); !errors.Is(err, dag.ErrGraphAbsent) {
		return out, fmt.Errorf("rejected graph was not absent: %v", err)
	}
	out.OriginalRejected = true
	if len(rewritten) > maxGraphJobs {
		return out, nil
	}
	candidate, err := startRunner(ctx, r, nil)
	if err != nil {
		return out, err
	}
	defer func() { err = errors.Join(err, closeApp(ctx, candidate.app)) }()
	elapsed, err := candidate.sample(ctx, rewritten, expected)
	if err != nil {
		return out, err
	}
	out.ElapsedNS, out.RewrittenChecked = elapsed, true
	return out, nil
}

func loadPromotedRecipe(path string) (recipe, error) {
	file, err := os.Open(path)
	if err != nil {
		return recipe{}, err
	}
	defer file.Close()
	const maxBytes = 256 << 10
	info, err := file.Stat()
	if err != nil {
		return recipe{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxBytes {
		return recipe{}, errors.New("optimizer report must be a regular JSON file of at most 256 KiB")
	}
	dec := json.NewDecoder(io.LimitReader(file, maxBytes))
	dec.DisallowUnknownFields()
	var previous report
	if err := dec.Decode(&previous); err != nil {
		return recipe{}, err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return recipe{}, errors.New("optimizer report must contain exactly one JSON object")
	}
	selected := previous.Board.Selected
	if previous.Baseline == baseline && previous.Status == search.Converged && previous.Board.Promoted &&
		selected.valid() && selected != baseline {
		for _, entry := range previous.Board.Receipts {
			if entry.Candidate.Phase == apply && entry.Candidate.Recipe == selected && qualifies(entry) {
				return selected, nil
			}
		}
	}
	return recipe{}, errors.New("optimizer report has no accepted recipe with an acceptance receipt")
}

type workloadGraph struct {
	nodes    []dag.Node[unit]
	expected []uint64
	skew     bool
}

type expansionScope struct {
	fixture
	graphs, samples int
	heavyWidth      int
}

func prepareWave(r recipe, scope expansionScope) []workloadGraph {
	graphs := make([]workloadGraph, scope.graphs)
	for i := range graphs {
		spec := scope.fixture
		spec.seed += uint64(i)
		// Round-robin across two domains gives each domain both heavy and light graphs.
		spec.skew = spec.skew && (len(graphs) == 1 || (i/2)%2 == 0)
		if spec.skew && scope.heavyWidth > spec.width {
			spec.width = scope.heavyWidth
		}
		graphs[i].nodes, graphs[i].expected = graph(r, spec)
		graphs[i].skew = spec.skew
	}
	return graphs
}

func openLayout(ctx context.Context, placement layout, budget scheduler.ResourceConfig) ([]*runner, error) {
	if placement.Domains < 1 || placement.Recipe.Workers < placement.Domains ||
		(placement.Routing == groupHeavy && placement.Domains != 2) ||
		budget.CPUSlots%placement.Domains != 0 || budget.DatabaseSlots%placement.Domains != 0 ||
		budget.NetworkSlots%placement.Domains != 0 || budget.LiveSlots%placement.Domains != 0 {
		return nil, errors.New("invalid worker or resource allocation across stores")
	}
	budget.CPUSlots /= placement.Domains
	budget.DatabaseSlots /= placement.Domains
	budget.NetworkSlots /= placement.Domains
	budget.LiveSlots /= placement.Domains
	runners := make([]*runner, 0, placement.Domains)
	for i := range placement.Domains {
		r := placement.Recipe
		r.Workers = placement.Recipe.Workers / placement.Domains
		if i < placement.Recipe.Workers%placement.Domains {
			r.Workers++
		}
		run, err := startRunnerWithBudget(ctx, r, budget, nil)
		if err != nil {
			return nil, errors.Join(err, closeRunners(ctx, runners))
		}
		runners = append(runners, run)
	}
	return runners, nil
}

func closeRunners(ctx context.Context, runners []*runner) error {
	var err error
	for _, runner := range runners {
		err = errors.Join(err, closeApp(ctx, runner.app))
	}
	return err
}

func runWave(ctx context.Context, runners []*runner, graphs []workloadGraph, routing string) (int64, []int64, error) {
	if len(graphs) == 1 {
		elapsed, err := runners[0].sample(ctx, graphs[0].nodes, graphs[0].expected)
		return elapsed, []int64{elapsed}, err
	}
	start := make(chan struct{})
	times := make([]int64, len(graphs))
	errs := make([]error, len(graphs))
	var started time.Time
	var group sync.WaitGroup
	for i, g := range graphs {
		store := i % len(runners)
		switch routing {
		case groupHeavy:
			store = 1
			if g.skew {
				store = 0
			}
		case pinDomain:
			store = 0
		}
		group.Go(func() {
			<-start
			queued := time.Since(started).Nanoseconds()
			times[i], errs[i] = runners[store].sample(ctx, g.nodes, g.expected)
			times[i] += queued
		})
	}
	started = time.Now()
	close(start)
	group.Wait()
	return time.Since(started).Nanoseconds(), times, errors.Join(errs...)
}

func summarizeWaves(graphs []workloadGraph, waves, latencies []int64) workloadResult {
	low, high := len(graphs[0].nodes), len(graphs[0].nodes)
	for _, graph := range graphs {
		jobs := len(graph.nodes)
		low, high = min(low, jobs), max(high, jobs)
	}
	if low == high {
		high = 0
	}
	return workloadResult{JobsPerGraph: low, MaxJobs: high, MedianWaveNS: percentile(waves, 1, 2), GraphP95NS: percentile(latencies, 95, 100)}
}

func compareExpansion(ctx context.Context, scope expansionScope, left, right layout, budget scheduler.ResourceConfig) (out expansionTrial, err error) {
	out = expansionTrial{
		Name: scope.name, Items: scope.width, HeavyItems: scope.heavyWidth, Graphs: scope.graphs,
		Samples: scope.samples, Budget: budget, Control: left, Candidate: right,
	}
	type measurements struct {
		runners   []*runner
		graphs    []workloadGraph
		routing   string
		waves     []int64
		latencies []int64
	}
	var sides [2]measurements
	for i, placement := range []layout{left, right} {
		runners, openErr := openLayout(ctx, placement, budget)
		if openErr != nil {
			return out, openErr
		}
		defer func() { err = errors.Join(err, closeRunners(ctx, runners)) }()
		graphs := prepareWave(placement.Recipe, scope)
		if _, _, err := runWave(ctx, runners, graphs, placement.Routing); err != nil {
			return out, err
		}
		sides[i] = measurements{
			runners: runners, graphs: graphs, routing: placement.Routing,
			waves: make([]int64, 0, scope.samples), latencies: make([]int64, 0, scope.samples*scope.graphs),
		}
	}
	ratios := make([]int64, 0, scope.samples)
	for i := range scope.samples {
		for n := range len(sides) {
			side := &sides[(i+n)%len(sides)]
			elapsed, latencies, err := runWave(ctx, side.runners, side.graphs, side.routing)
			if err != nil {
				return out, err
			}
			side.waves = append(side.waves, elapsed)
			side.latencies = append(side.latencies, latencies...)
		}
		a, b := sides[0].waves[i], sides[1].waves[i]
		ratios = append(ratios, int64(1_000_000*float64(b)/float64(a)))
		if b < a {
			out.Wins++
		}
	}
	out.Before = summarizeWaves(sides[0].graphs, sides[0].waves, sides[0].latencies)
	out.After = summarizeWaves(sides[1].graphs, sides[1].waves, sides[1].latencies)
	out.PairedRatio = float64(percentile(ratios, 1, 2)) / 1_000_000
	out.Qualified = out.Wins*4 >= scope.samples*3 && out.PairedRatio <= .95 && out.After.GraphP95NS <= out.Before.GraphP95NS
	return out, nil
}

func checkCheckpointContract(ctx context.Context, proposed recipe) (out checkpointEvidence, err error) {
	f := fixture{width: 16, seed: 381, skew: true}
	nodes, expected := graph(baseline, f)
	out.RetainedRecipe = baseline
	control, err := startRunner(ctx, baseline, nil)
	if err != nil {
		return out, err
	}
	defer func() { err = errors.Join(err, closeApp(ctx, control.app)) }()
	times := make([]int64, 0, 16)
	for range cap(times) {
		sample, err := control.sample(ctx, nodes, expected)
		if err != nil {
			return out, err
		}
		times = append(times, sample)
	}
	out.RetainedP95NS = percentile(times, 95, 100)

	// This application's contract exposes both intermediate checkpoints for
	// each individual partition. Check identity in addition to the final output.
	original, err := control.handle.Await(ctx, "1")
	if err != nil {
		return out, err
	}
	candidate, err := startRunner(ctx, proposed, nil)
	if err != nil {
		return out, err
	}
	defer func() { err = errors.Join(err, closeApp(ctx, candidate.app)) }()
	newNodes, _ := graph(proposed, f)
	if _, err := candidate.sample(ctx, newNodes, expected); err != nil {
		return out, err
	}
	changed, err := candidate.handle.Await(ctx, "1")
	if err != nil {
		return out, err
	}
	for _, node := range nodes {
		if node.Input.Operation != first && node.Input.Operation != second {
			continue
		}
		out.Required++
		oldValue := original.Values[node.ID]
		if len(oldValue) != 1 {
			return out, fmt.Errorf("missing original checkpoint %s", node.ID)
		}
		newValue := changed.Values[node.ID]
		if len(newValue) == 1 && newValue[0] == oldValue[0] {
			out.Available++
		}
	}
	out.Compatible = out.Available == out.Required
	return out, nil
}

func verifyDomainIsolation(ctx context.Context, r recipe, budget scheduler.ResourceConfig) (err error) {
	partitions, err := openLayout(ctx, layout{Recipe: r, Domains: 2}, budget)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, closeRunners(ctx, partitions)) }()
	left, right := partitions[0].handle, partitions[1].handle
	root := dag.Node[unit]{ID: "root", Input: unit{Operation: fused, Seed: 5, Count: 1}}
	child := dag.Node[unit]{ID: "child", Input: unit{Operation: reduce, Count: 1}, DependsOn: []string{"root"}}
	if err := left.Create(ctx, "isolated", []dag.Node[unit]{root}); err != nil {
		return err
	}
	if err := right.Append(ctx, "isolated", []dag.Node[unit]{child}); !errors.Is(err, dag.ErrGraphAbsent) {
		return fmt.Errorf("independent store unexpectedly addressed a different domain: %v", err)
	}
	if err := left.Append(ctx, "isolated", []dag.Node[unit]{child}); err != nil {
		return err
	}
	if err := left.Seal(ctx, "isolated"); err != nil {
		return err
	}
	got, err := left.Await(ctx, "isolated")
	if err != nil {
		return err
	}
	want := transform(transform(transform(5, work(0, false), 1), work(0, false), 2), work(0, false), 3)
	if !got.Done() || len(got.Values["child"]) != 1 || got.Values["child"][0] != want {
		return errors.New("same-domain append did not execute correctly")
	}
	return nil
}

func expand(ctx context.Context, selected recipe) (out expansionReport, err error) {
	start := time.Now()
	out = expansionReport{SourceRecipe: selected, AppliedRecipe: baseline}
	defer func() { out.ElapsedNS = time.Since(start).Nanoseconds() }()
	budget := localBudget
	budget.NetworkSlots = 4
	before, after := layout{Recipe: baseline, Domains: 1}, layout{Recipe: selected, Domains: 1}
	for _, scope := range []expansionScope{
		{fixture: fixture{"wide-single", 320, 811, true}, graphs: 1, samples: 16},
		{fixture: fixture{"mixed-concurrent", 96, 971, true}, graphs: 8, samples: 20},
	} {
		trial, err := compareExpansion(ctx, scope, before, after, budget)
		if err != nil {
			return out, err
		}
		out.Trials = append(out.Trials, trial)
	}
	if out.Trials[0].Qualified && out.Trials[1].Qualified {
		if err := checkFaults(ctx, selected); err != nil {
			return out, err
		}
		out.AppliedRecipe = selected
	}
	out.Checkpoint, err = checkCheckpointContract(ctx, selected)
	if err != nil {
		return out, err
	}
	if out.AppliedRecipe != baseline && selected.Workers >= 2 {
		if err := verifyDomainIsolation(ctx, selected, budget); err != nil {
			return out, err
		}
		out.DomainIsolation = true
		for _, spread := range []struct {
			name    string
			routing string
		}{
			{"balanced-domains", ""},
			{"heavy-graphs-in-one-domain", groupHeavy},
			{"tenant-pinned-to-one-domain", pinDomain},
		} {
			scope := expansionScope{fixture: fixture{spread.name, 96, 1297, true}, graphs: 8, samples: 24, heavyWidth: 320}
			partitioned, err := compareExpansion(ctx, scope, after,
				layout{Recipe: selected, Domains: 2, Routing: spread.routing}, budget)
			if err != nil {
				return out, err
			}
			out.Trials = append(out.Trials, partitioned)
		}
	}
	if out.AppliedRecipe != baseline {
		evidence, err := checkGraphLimit(ctx, selected, fixture{width: 2048, seed: 829, skew: true})
		if err != nil {
			return out, err
		}
		out.GraphLimit = &evidence
	}
	return out, nil
}
