package stepharbor

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/dag/model"
	"github.com/liangyt123/stepharbor/src/workflow"
)

// GraphHandle uses the graph store for admission and checkpoints.
// A graph is sealed on Submit or Run. Create/Append/Seal allow runtime
// expansion with explicit, durable topology boundaries.
type GraphHandle[Q, R any] struct {
	app    *App
	store  dag.Store
	plan   *workflow.Plan[dag.Task[Q, R], R]
	limits dag.Limits
}

type graphResultBatchReader interface {
	LoadGraphResults(context.Context, []string, func(int, []byte) error) error
}

type graphSnapshotResultReader interface {
	LoadGraphSnapshotResults(context.Context, dag.GraphSnapshot, func(int, []byte) error) error
}

type graphParentResultReader interface {
	LoadGraphParentResults(context.Context, string, string, func(int, int, string, []byte) error) error
}

// BindDAG registers one existing workflow plan as the graph node executor.
// The entry step reads committed parent results in declaration order. A
// replay-safe first step can execute in the same attempt. Register before App.Start.
func BindDAG[Q, R any](a *App, name, version string, limits dag.Limits, child *workflow.Plan[dag.Task[Q, R], R]) (*GraphHandle[Q, R], error) {
	if a == nil || child == nil || a.backend.graph == nil {
		return nil, errors.New("stepharbor: graph-capable storage and child plan required")
	}
	if err := (dag.GraphSpec{ID: "validate", MaxNodes: limits.MaxNodes, MaxParallel: limits.MaxParallel}).Validate(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := a.backend.graph(ctx)
	if err != nil {
		return nil, err
	}
	batchReader, _ := store.(graphResultBatchReader)
	parentReader, _ := store.(graphParentResultReader)
	decode := child.RecordCodec().Unmarshal
	p, err := child.WithReplaySafeEntry(name, version, "dag-parents", func(ctx context.Context, info workflow.StepContext, task dag.Task[Q, R]) (workflow.Outcome[dag.Task[Q, R]], error) {
		if parentReader != nil {
			task.Parents = []dag.Parent[R]{}
			if err := parentReader.LoadGraphParentResults(ctx, info.Subject, task.ID, func(i, count int, id string, raw []byte) error {
				if i == 0 {
					task.Parents = make([]dag.Parent[R], count)
				}
				parent := &task.Parents[i]
				parent.ID = id
				return decode(raw, &parent.Value)
			}); err != nil {
				return workflow.Outcome[dag.Task[Q, R]]{}, err
			}
			return workflow.Continue(task), nil
		}
		refs, err := store.Parents(ctx, info.Subject, task.ID)
		if err != nil {
			return workflow.Outcome[dag.Task[Q, R]]{}, err
		}
		if batchReader != nil && len(refs) > 1 {
			ids := make([]string, len(refs))
			task.Parents = make([]dag.Parent[R], len(refs))
			for i, ref := range refs {
				ids[i] = ref.JobID
				task.Parents[i].ID = ref.ID
			}
			if err := batchReader.LoadGraphResults(ctx, ids, func(i int, raw []byte) error {
				return decode(raw, &task.Parents[i].Value)
			}); err != nil {
				return workflow.Outcome[dag.Task[Q, R]]{}, err
			}
			return workflow.Continue(task), nil
		}
		task.Parents = make([]dag.Parent[R], 0, len(refs))
		for _, ref := range refs {
			value, err := child.LoadResult(ctx, a.backend.base, ref.JobID)
			if err != nil {
				return workflow.Outcome[dag.Task[Q, R]]{}, err
			}
			task.Parents = append(task.Parents, dag.Parent[R]{ID: ref.ID, Value: value})
		}
		return workflow.Continue(task), nil
	})
	if err != nil {
		return nil, err
	}
	cfg, err := a.workerConfig(WorkerInfo{Name: p.Name(), Version: p.Version(), Role: ChildWorker}, a.cfg.Workers)
	if err != nil {
		return nil, err
	}
	store = bindGraphLease(store, child, p.Kind("~dag-run"), p.Version(), &cfg)
	w, err := p.NewWorker(store.WorkerStore(), a.backend.base, cfg)
	if err != nil {
		return nil, err
	}
	if err := a.register(registration{registrationName(p), w}); err != nil {
		return nil, err
	}
	return &GraphHandle[Q, R]{app: a, store: store, plan: p, limits: limits}, nil
}

// Limits returns the immutable admission limits of this binding.
func (h *GraphHandle[Q, R]) Limits() dag.Limits { return h.limits }

// RunID is stable for the same binding name, version, and logical ID.
func (h *GraphHandle[Q, R]) RunID(id string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%q:%q:%q", h.plan.Name(), h.plan.Version(), id))))
}

func (h *GraphHandle[Q, R]) specs(ctx context.Context, id string, nodes []dag.Node[Q]) ([]dag.NodeSpec, error) {
	run := h.RunID(id)
	out := make([]dag.NodeSpec, 0, len(nodes))
	now := time.Now()
	for _, n := range nodes {
		job, err := h.plan.NewJob(ctx, model.JobID(run, n.ID), run, dag.Task[Q, R]{ID: n.ID, GraphID: id, Input: n.Input}, now)
		if err != nil {
			return nil, err
		}
		out = append(out, dag.NodeSpec{ID: n.ID, Parents: n.DependsOn, Job: job})
	}
	return out, nil
}

func (h *GraphHandle[Q, R]) begin(ctx context.Context, id string) (context.Context, func(), error) {
	if !validID(id) {
		return nil, nil, errors.New("stepharbor: invalid graph ID")
	}
	return h.app.begin(ctx)
}

func (h *GraphHandle[Q, R]) create(ctx context.Context, id string, nodes []dag.Node[Q], sealed bool, options ...TransactionWrite) error {
	effect, err := submissionEffect(options)
	if err != nil {
		return err
	}
	if effect != nil && !sealed {
		return errors.New("stepharbor: transaction write requires sealed graph admission")
	}
	ctx, end, err := h.begin(ctx, id)
	if err != nil {
		return err
	}
	defer end()
	specs, err := h.specs(ctx, id, nodes)
	if err != nil {
		return err
	}
	spec := dag.GraphSpec{ID: h.RunID(id), MaxNodes: h.limits.MaxNodes, MaxParallel: h.limits.MaxParallel, Sealed: sealed}
	if effect != nil {
		return h.createWithEffect(ctx, spec, specs, effect)
	}
	return h.store.Create(ctx, spec, specs)
}

func (h *GraphHandle[Q, R]) Submit(ctx context.Context, id string, nodes []dag.Node[Q], options ...TransactionWrite) error {
	return h.create(ctx, id, nodes, true, options...)
}

func (h *GraphHandle[Q, R]) Create(ctx context.Context, id string, nodes []dag.Node[Q]) error {
	return h.create(ctx, id, nodes, false)
}

func (h *GraphHandle[Q, R]) Append(ctx context.Context, id string, nodes []dag.Node[Q]) error {
	ctx, end, err := h.begin(ctx, id)
	if err != nil {
		return err
	}
	defer end()
	specs, err := h.specs(ctx, id, nodes)
	if err != nil {
		return err
	}
	return h.store.Append(ctx, h.RunID(id), specs)
}

func (h *GraphHandle[Q, R]) Seal(ctx context.Context, id string) error {
	ctx, end, err := h.begin(ctx, id)
	if err != nil {
		return err
	}
	defer end()
	return h.store.Seal(ctx, h.RunID(id))
}

func (h *GraphHandle[Q, R]) Cancel(ctx context.Context, id, reason string) error {
	ctx, end, err := h.begin(ctx, id)
	if err != nil {
		return err
	}
	defer end()
	return h.store.Cancel(ctx, h.RunID(id), reason)
}

func (h *GraphHandle[Q, R]) Snapshot(ctx context.Context, id string) (dag.GraphSnapshot, error) {
	ctx, end, err := h.begin(ctx, id)
	if err != nil {
		return dag.GraphSnapshot{}, err
	}
	defer end()
	return h.store.Snapshot(ctx, h.RunID(id))
}

// PartialResult reads a snapshot and only the persisted outputs of succeeded
// nodes, including on an open graph. It never waits, appends or seals.
func (h *GraphHandle[Q, R]) PartialResult(ctx context.Context, id string) (dag.Result[R], error) {
	ctx, end, err := h.begin(ctx, id)
	if err != nil {
		return dag.Result[R]{}, err
	}
	defer end()
	snapshot, err := h.store.Snapshot(ctx, h.RunID(id))
	if err != nil {
		return dag.Result[R]{}, err
	}
	return h.loadResults(ctx, snapshot)
}

func (h *GraphHandle[Q, R]) loadResults(ctx context.Context, snapshot dag.GraphSnapshot) (dag.Result[R], error) {
	if reader, ok := h.store.(graphSnapshotResultReader); ok && len(snapshot.Nodes) > 1 {
		count := 0
		for _, node := range snapshot.Nodes {
			if node.Status == dag.Succeeded {
				count++
			}
		}
		values := make(map[string]R, count)
		decode := h.plan.RecordCodec().Unmarshal
		if err := reader.LoadGraphSnapshotResults(ctx, snapshot, func(i int, raw []byte) error {
			var value R
			if err := decode(raw, &value); err != nil {
				return err
			}
			values[snapshot.Nodes[i].ID] = value
			return nil
		}); err != nil {
			return dag.Result[R]{}, err
		}
		return dag.Result[R]{GraphSnapshot: snapshot, Values: values}, nil
	}
	if reader, ok := h.store.(graphResultBatchReader); ok && len(snapshot.Nodes) > 1 {
		jobIDs := make([]string, 0, len(snapshot.Nodes))
		nodeIDs := make([]string, 0, len(snapshot.Nodes))
		for _, node := range snapshot.Nodes {
			if node.Status == dag.Succeeded {
				jobIDs = append(jobIDs, node.JobID)
				nodeIDs = append(nodeIDs, node.ID)
			}
		}
		values := make(map[string]R, len(jobIDs))
		decode := h.plan.RecordCodec().Unmarshal
		if err := reader.LoadGraphResults(ctx, jobIDs, func(i int, raw []byte) error {
			var value R
			if err := decode(raw, &value); err != nil {
				return err
			}
			values[nodeIDs[i]] = value
			return nil
		}); err != nil {
			return dag.Result[R]{}, err
		}
		return dag.Result[R]{GraphSnapshot: snapshot, Values: values}, nil
	}
	result := dag.Result[R]{GraphSnapshot: snapshot, Values: make(map[string]R)}
	for _, node := range snapshot.Nodes {
		if node.Status == dag.Succeeded {
			value, err := h.plan.LoadResult(ctx, h.app.backend.base, node.JobID)
			if err != nil {
				return dag.Result[R]{}, err
			}
			result.Values[node.ID] = value
		}
	}
	return result, nil
}

// Await observes terminal state without occupying a worker. It uses store
// notifications when available. A cancelled wait does not cancel the graph.
func (h *GraphHandle[Q, R]) Await(ctx context.Context, id string) (dag.Result[R], error) {
	ctx, end, err := h.begin(ctx, id)
	if err != nil {
		return dag.Result[R]{}, err
	}
	defer end()
	run := h.RunID(id)
	if store, ok := h.store.(interface {
		AwaitGraph(context.Context, string) (dag.GraphSnapshot, error)
	}); ok {
		snapshot, err := store.AwaitGraph(ctx, run)
		if err != nil {
			return dag.Result[R]{}, err
		}
		return h.loadResults(ctx, snapshot)
	}
	poll := func(ctx context.Context, id string) (dag.GraphSnapshot, bool, error) {
		snapshot, err := h.store.Snapshot(ctx, id)
		return snapshot, snapshot.Done(), err
	}
	if store, ok := h.store.(interface {
		SnapshotIfDone(context.Context, string) (dag.GraphSnapshot, bool, error)
	}); ok {
		poll = store.SnapshotIfDone
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		snapshot, done, err := poll(ctx, run)
		if err != nil {
			return dag.Result[R]{}, err
		}
		if done {
			return h.loadResults(ctx, snapshot)
		}
		select {
		case <-ctx.Done():
			return dag.Result[R]{}, ctx.Err()
		case <-ticker.C:
		}
	}
}

func (h *GraphHandle[Q, R]) Run(ctx context.Context, id string, nodes []dag.Node[Q]) (dag.Result[R], error) {
	if err := h.Submit(ctx, id, nodes); err != nil {
		return dag.Result[R]{}, err
	}
	return h.Await(ctx, id)
}
