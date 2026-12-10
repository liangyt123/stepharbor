package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/plugins/storage/preset"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/recovery"
	"github.com/liangyt123/stepharbor/src/scheduler"
	"github.com/liangyt123/stepharbor/src/worker"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type recipe struct {
	Workers    int  `json:"workers"`
	Parallel   int  `json:"parallel"`
	Chunk      int  `json:"chunk"`
	Fuse       bool `json:"fuse"`
	HeavyFirst bool `json:"heavy_first"`
}

var baseline = recipe{Workers: 4, Parallel: 4, Chunk: 1}

func (r recipe) valid() bool {
	return r.Workers >= 1 && r.Workers <= 16 && r.Parallel >= 1 && r.Parallel <= 16 && r.Chunk >= 1 && r.Chunk <= 16
}

type fixture struct {
	name  string
	width int
	seed  uint64
	skew  bool
}

type unit struct {
	Operation    int
	Start, Count int
	Seed         uint64
	Skew         bool
	Values       []uint64
}

const (
	first = iota
	second
	third
	fused
	reduce
)

type input = dag.Task[unit, []uint64]

func work(index int, skew bool) int {
	if skew && index%7 == 0 {
		return 24000
	}
	return 2000
}

func transform(x uint64, steps int, salt uint64) uint64 {
	for i := range steps {
		x ^= (x << 13) + salt + uint64(i)
		x ^= x >> 7
		x ^= x << 17
	}
	return x
}

func compute(t input) ([]uint64, error) {
	u := t.Input
	if u.Operation == reduce {
		out := make([]uint64, 0, u.Count)
		for _, parent := range t.Parents {
			out = append(out, parent.Value...)
		}
		return out, nil
	}
	out := make([]uint64, u.Count)
	if u.Operation == second || u.Operation == third {
		if len(t.Parents) != 1 || len(t.Parents[0].Value) != u.Count {
			return nil, errors.New("unexpected partition input")
		}
		copy(out, t.Parents[0].Value)
	}
	for i := range out {
		cost := work(u.Start+i, u.Skew)
		switch u.Operation {
		case first:
			out[i] = transform(u.Seed+uint64(u.Start+i), cost, 1)
		case second:
			out[i] = transform(out[i], cost, 2)
		case third:
			out[i] = transform(out[i], cost, 3)
		case fused:
			x := transform(u.Seed+uint64(u.Start+i), cost, 1)
			out[i] = transform(transform(x, cost, 2), cost, 3)
		default:
			return nil, errors.New("unknown DAG operation")
		}
	}
	return out, nil
}

func graph(r recipe, f fixture) ([]dag.Node[unit], []uint64) {
	type partition struct{ start, count, cost int }
	partitions := make([]partition, 0, (f.width+r.Chunk-1)/r.Chunk)
	expected := make([]uint64, f.width)
	for start := 0; start < f.width; start += r.Chunk {
		part := partition{start: start, count: min(r.Chunk, f.width-start)}
		for i := start; i < start+part.count; i++ {
			cost := work(i, f.skew)
			part.cost += cost
			expected[i] = transform(transform(transform(f.seed+uint64(i), cost, 1), cost, 2), cost, 3)
		}
		partitions = append(partitions, part)
	}
	if r.HeavyFirst {
		slices.SortStableFunc(partitions, func(a, b partition) int { return b.cost - a.cost })
	}

	nodes := make([]dag.Node[unit], 0, len(partitions)*3+1)
	tails := make([]string, len(partitions))
	for _, part := range partitions {
		id := "part-" + strconv.Itoa(part.start)
		value := unit{Start: part.start, Count: part.count, Seed: f.seed, Skew: f.skew}
		if r.Fuse {
			value.Operation = fused
			nodes = append(nodes, dag.Node[unit]{ID: id, Input: value})
		} else {
			a, b := value, value
			a.Operation, b.Operation, value.Operation = first, second, third
			nodes = append(nodes, dag.Node[unit]{ID: id + "-a", Input: a},
				dag.Node[unit]{ID: id + "-b", Input: b, DependsOn: []string{id + "-a"}},
				dag.Node[unit]{ID: id, Input: value, DependsOn: []string{id + "-b"}})
		}
		tails[part.start/r.Chunk] = id
	}
	return append(nodes, dag.Node[unit]{ID: "reduce", Input: unit{Operation: reduce, Count: f.width}, DependsOn: tails}), expected
}

type runner struct {
	app      *stepharbor.App
	handle   *stepharbor.GraphHandle[unit, []uint64]
	sequence atomic.Uint64
}

var localBudget = scheduler.ResourceConfig{CPUSlots: 4, DatabaseSlots: 4, NetworkSlots: 1, LiveSlots: 16}

const maxGraphJobs = 1000

func closeApp(ctx context.Context, app *stepharbor.App) error {
	if ctx.Err() != nil {
		return app.Abort()
	}
	return app.Close()
}

func startRunner(ctx context.Context, r recipe, hook func(context.Context, input) error) (*runner, error) {
	return startRunnerWithBudget(ctx, r, localBudget, hook)
}

func startRunnerWithBudget(ctx context.Context, r recipe, budget scheduler.ResourceConfig, hook func(context.Context, input) error) (*runner, error) {
	cfg := preset.Memory(preset.WithWorkers(r.Workers))
	cfg.Resources = budget
	cfg.ConfigureWorker = func(_ stepharbor.WorkerInfo, c *worker.Config) error {
		c.Poll = 10 * time.Millisecond
		c.Recovery = recovery.Policy{MaxAttempts: 2, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond}
		return nil
	}
	app, err := stepharbor.Open(ctx, cfg)
	if err != nil {
		return nil, err
	}
	plan, err := workflow.Flow(record.RecordOptions{}, "kernel", "1", func(t input) []uint64 { return t.Input.Values },
		workflow.Transform("compute", func(ctx context.Context, t input) (input, error) {
			if hook != nil {
				if err := hook(ctx, t); err != nil {
					return t, err
				}
			}
			values, err := compute(t)
			t.Input.Values = values
			return t, err
		}))
	if err != nil {
		return nil, errors.Join(err, closeApp(ctx, app))
	}
	handle, err := stepharbor.BindDAG(app, "measure", "1", dag.Limits{MaxNodes: maxGraphJobs, MaxParallel: r.Parallel}, plan)
	if err == nil {
		err = app.Start(ctx)
	}
	if err != nil {
		return nil, errors.Join(err, closeApp(ctx, app))
	}
	return &runner{app: app, handle: handle}, nil
}

func (r *runner) sample(ctx context.Context, nodes []dag.Node[unit], expected []uint64) (int64, error) {
	id := strconv.FormatUint(r.sequence.Add(1), 10)
	start := time.Now()
	result, err := r.handle.Run(ctx, id, nodes)
	elapsed := time.Since(start).Nanoseconds()
	if err != nil {
		return 0, err
	}
	if !result.Done() || len(result.Values) != len(nodes) || !slices.Equal(result.Values["reduce"], expected) {
		return 0, fmt.Errorf("graph %s produced unexpected results", id)
	}
	return elapsed, nil
}

// Check both recovery and cancellation using the selected execution recipe.
func checkFaults(ctx context.Context, r recipe) (err error) {
	entered, release := make(chan struct{}), make(chan struct{})
	var attempts, cancelledReduce atomic.Int32
	runner, err := startRunner(ctx, r, func(ctx context.Context, t input) error {
		if t.GraphID == "retry" && (t.ID == "part-0-a" || (r.Fuse && t.ID == "part-0")) && attempts.Add(1) == 1 {
			return errors.New("injected transient failure")
		}
		if t.GraphID == "cancel" {
			if t.Input.Operation == reduce {
				cancelledReduce.Add(1)
			}
			if t.ID == "part-0-a" || (r.Fuse && t.ID == "part-0") {
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, closeApp(ctx, runner.app)) }()
	defer close(release)
	nodes, expected := graph(r, fixture{width: 24, seed: 99})
	result, err := runner.handle.Run(ctx, "retry", nodes)
	if err != nil || attempts.Load() != 2 || !result.Done() ||
		len(result.Values) != len(nodes) || !slices.Equal(result.Values["reduce"], expected) {
		return errors.Join(errors.New("retry changed the final result"), err)
	}
	if err := runner.handle.Submit(ctx, "cancel", nodes); err != nil {
		return err
	}
	select {
	case <-entered:
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := runner.handle.Cancel(ctx, "cancel", "optimizer cancellation check"); err != nil {
		return err
	}
	result, err = runner.handle.Await(ctx, "cancel")
	if err != nil {
		return err
	}
	for _, node := range result.Nodes {
		if node.ID == "reduce" && node.Status == dag.Cancelled && cancelledReduce.Load() == 0 {
			return nil
		}
	}
	return errors.New("cancelled DAG released the reduce task or missed cancellation")
}
