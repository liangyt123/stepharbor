package memory

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/hashicorp/go-memdb"
	"github.com/liangyt123/stepharbor/src/dag/model"
	"github.com/liangyt123/stepharbor/src/queue"
)

// GraphStore shares the queue's transaction domain and stores staged jobs
// directly, without serializing the job envelope.
type GraphStore struct {
	base *Store
}

type graphRun struct {
	model.GraphSpec
	Count, InFlight, Terminal int
}

type graphNode struct {
	ID, RunID, NodeID string
	Status            model.Status
	Remaining         int
	Position          int
	Job               queue.Job
	Error             string
}

type graphEdge struct {
	ID, ParentID, ChildID string
	Position              int
}

// graphReadyIndex orders eligible nodes by graph and admission position.
// memdb updates index membership with the node in the same transaction.
type graphReadyIndex struct {
	memdb.StringFieldIndex
}

func (idx graphReadyIndex) FromObject(raw any) (bool, []byte, error) {
	node := raw.(*graphNode)
	if node.Status != model.Pending || node.Remaining != 0 {
		return false, nil, nil
	}
	key := make([]byte, len(node.RunID)+1+8)
	copy(key, node.RunID)
	binary.BigEndian.PutUint64(key[len(node.RunID)+1:], uint64(node.Position))
	return true, key, nil
}

func (idx graphReadyIndex) PrefixFromArgs(args ...any) ([]byte, error) {
	// Keep the terminator so a lookup for "run" excludes "run-other".
	return idx.FromArgs(args...)
}

var _ model.Store = (*GraphStore)(nil)

func (s *Store) Graphs() *GraphStore { return &GraphStore{base: s} }

func loadGraph(tx *memdb.Txn, id string) (graphRun, error) {
	v, err := tx.First("dag_runs", "id", id)
	if err != nil {
		return graphRun{}, err
	}
	if v == nil {
		return graphRun{}, model.ErrGraphAbsent
	}
	return *v.(*graphRun), nil
}

func loadNode(tx *memdb.Txn, id string) (graphNode, error) {
	v, err := tx.First("dag_nodes", "id", id)
	if err != nil {
		return graphNode{}, err
	}
	if v == nil {
		return graphNode{}, fmt.Errorf("dag memory: node %q not found", id)
	}
	return *v.(*graphNode), nil
}

func graphNodes(tx *memdb.Txn, id string) ([]graphNode, error) {
	it, err := tx.Get("dag_nodes", "run", id)
	if err != nil {
		return nil, err
	}
	var nodes []graphNode
	for v := it.Next(); v != nil; v = it.Next() {
		nodes = append(nodes, *v.(*graphNode))
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Position < nodes[j].Position })
	return nodes, nil
}

func graphEdges(tx *memdb.Txn, index, id string) ([]graphEdge, error) {
	it, err := tx.Get("dag_edges", index, id)
	if err != nil {
		return nil, err
	}
	var edges []graphEdge
	for v := it.Next(); v != nil; v = it.Next() {
		edges = append(edges, *v.(*graphEdge))
	}
	return edges, nil
}

func (s *GraphStore) Create(ctx context.Context, spec model.GraphSpec, nodes []model.NodeSpec) error {
	if err := spec.Validate(); err != nil {
		return err
	}
	if err := model.ValidateNodes(spec.ID, nodes); err != nil {
		return err
	}
	return s.base.Transact(ctx, func(raw queue.Transaction) error {
		tx := raw.(*transaction)
		v, err := tx.inner.First("dag_runs", "id", spec.ID)
		if err != nil {
			return err
		}
		if v != nil {
			return model.ErrGraphExists
		}
		run := graphRun{GraphSpec: spec}
		return s.append(ctx, tx, &run, nodes)
	})
}

func (s *GraphStore) Append(ctx context.Context, id string, nodes []model.NodeSpec) error {
	if err := model.ValidateNodes(id, nodes); err != nil {
		return err
	}
	return s.base.Transact(ctx, func(raw queue.Transaction) error {
		tx := raw.(*transaction)
		run, err := loadGraph(tx.inner, id)
		if err != nil {
			return err
		}
		if run.Sealed {
			return model.ErrGraphSealed
		}
		return s.append(ctx, tx, &run, nodes)
	})
}

func (s *GraphStore) append(ctx context.Context, tx *transaction, run *graphRun, specs []model.NodeSpec) error {
	if len(specs) > run.MaxNodes-run.Count {
		return errors.New("dag memory: node budget exceeded")
	}
	for _, spec := range specs {
		v, err := tx.inner.First("dag_nodes", "id", spec.Job.ID)
		if err != nil {
			return err
		}
		if v != nil {
			return errors.New("dag memory: duplicate node")
		}
		node := graphNode{ID: spec.Job.ID, RunID: run.ID, NodeID: spec.ID, Status: model.Pending, Position: run.Count}
		for i, p := range spec.Parents {
			parent, err := loadNode(tx.inner, model.JobID(run.ID, p))
			if err != nil {
				return err
			}
			edge := graphEdge{ID: parent.ID + ":" + node.ID, ParentID: parent.ID, ChildID: node.ID, Position: i}
			if err := tx.inner.Insert("dag_edges", &edge); err != nil {
				return err
			}
			switch parent.Status {
			case model.Succeeded:
			case model.Failed, model.Cancelled, model.Blocked:
				node.Status = model.Blocked
				node.Error = "dependency did not succeed"
			default:
				node.Remaining++
			}
		}
		if node.Status == model.Blocked {
			run.Terminal++
		} else {
			node.Job = cloneJob(spec.Job)
		}
		if err := tx.inner.Insert("dag_nodes", &node); err != nil {
			return err
		}
		run.Count++
	}
	return s.dispatch(ctx, tx, run)
}

func (s *GraphStore) dispatch(ctx context.Context, tx *transaction, run *graphRun) error {
	if run.InFlight < 0 || run.InFlight > run.MaxParallel || run.Terminal < 0 || run.Terminal+run.InFlight > run.Count {
		return errors.New("dag memory: invalid graph counters")
	}
	if run.InFlight < run.MaxParallel {
		ready, err := tx.inner.Get("dag_nodes", "ready_prefix", run.ID)
		if err != nil {
			return err
		}
		for run.InFlight < run.MaxParallel {
			raw := ready.Next()
			if raw == nil {
				break
			}
			node := *raw.(*graphNode)
			if err := s.base.Enqueue(ctx, tx, node.Job); err != nil {
				return err
			}
			node.Status, node.Job = model.Queued, queue.Job{}
			if err := tx.inner.Insert("dag_nodes", &node); err != nil {
				return err
			}
			run.InFlight++
		}
	}
	return putGraphRun(tx, run)
}

func putGraphRun(tx *transaction, run *graphRun) error {
	if err := tx.inner.Insert("dag_runs", run); err != nil {
		return err
	}
	if run.Sealed && run.Terminal == run.Count {
		tx.graphResults = append(tx.graphResults, run.ID)
	}
	return nil
}

func (s *GraphStore) Seal(ctx context.Context, id string) error {
	return s.base.Transact(ctx, func(raw queue.Transaction) error {
		tx := raw.(*transaction)
		run, err := loadGraph(tx.inner, id)
		if err != nil {
			return err
		}
		run.Sealed = true
		return putGraphRun(tx, &run)
	})
}

// AwaitGraph waits for the terminal commit before materializing graph nodes.
func (s *GraphStore) AwaitGraph(ctx context.Context, id string) (model.GraphSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return model.GraphSnapshot{}, err
	}
	terminal, release := s.base.graphResults.SubscribeResult(id)
	defer release()
	tx := s.base.db.Txn(false)
	run, err := loadGraph(tx, id)
	tx.Abort()
	if err != nil {
		return model.GraphSnapshot{}, err
	}
	if !run.Sealed || run.Terminal != run.Count {
		select {
		case <-ctx.Done():
			return model.GraphSnapshot{}, ctx.Err()
		case <-terminal:
		}
	}
	return s.Snapshot(ctx, id)
}

func (s *GraphStore) Snapshot(ctx context.Context, id string) (model.GraphSnapshot, error) {
	var snapshot model.GraphSnapshot
	if err := ctx.Err(); err != nil {
		return snapshot, err
	}
	tx := s.base.db.Txn(false)
	defer tx.Abort()
	run, err := loadGraph(tx, id)
	if err != nil {
		return snapshot, err
	}
	nodes, err := graphNodes(tx, id)
	if err != nil {
		return snapshot, err
	}
	snapshot.GraphSpec = run.GraphSpec
	snapshot.InFlight, snapshot.Terminal = run.InFlight, run.Terminal
	for _, node := range nodes {
		snapshot.Nodes = append(snapshot.Nodes, model.GraphNode{ID: node.NodeID, JobID: node.ID, Status: node.Status, Remaining: node.Remaining, Error: node.Error})
	}
	return snapshot, nil
}

func (s *GraphStore) Parents(ctx context.Context, run, node string) ([]model.ParentRef, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !model.ValidID(run) || !model.ValidID(node) {
		return nil, errors.New("dag memory: invalid node identity")
	}
	tx := s.base.db.Txn(false)
	defer tx.Abort()
	id := model.JobID(run, node)
	if _, err := loadNode(tx, id); err != nil {
		return nil, err
	}
	edges, err := graphEdges(tx, "child", id)
	if err != nil {
		return nil, err
	}
	sort.Slice(edges, func(i, j int) bool { return edges[i].Position < edges[j].Position })
	out := make([]model.ParentRef, 0, len(edges))
	for _, edge := range edges {
		parent, err := loadNode(tx, edge.ParentID)
		if err != nil {
			return nil, err
		}
		out = append(out, model.ParentRef{ID: parent.NodeID, JobID: parent.ID})
	}
	return out, nil
}

func (s *GraphStore) finish(ctx context.Context, raw queue.Transaction, id string, status model.Status, reason string) error {
	tx, err := s.base.transaction(raw)
	if err != nil {
		return err
	}
	node, err := loadNode(tx.inner, id)
	if err != nil {
		return err
	}
	run, err := loadGraph(tx.inner, node.RunID)
	if err != nil {
		return err
	}
	if node.Status != model.Queued || run.InFlight < 1 {
		return errors.New("dag memory: invalid terminal transition")
	}
	node.Status, node.Error = status, reason
	if err := tx.inner.Insert("dag_nodes", &node); err != nil {
		return err
	}
	run.InFlight--
	run.Terminal++
	todo := []string{id}
	for len(todo) > 0 {
		edges, err := tx.inner.Get("dag_edges", "parent", todo[0])
		if err != nil {
			return err
		}
		todo = todo[1:]
		// Dependency updates only write the node index. Stream the immutable
		// edge records without copying the adjacency list inside the writer.
		for raw := edges.Next(); raw != nil; raw = edges.Next() {
			edge := raw.(*graphEdge)
			child, err := loadNode(tx.inner, edge.ChildID)
			if err != nil {
				return err
			}
			if child.Status == model.Blocked {
				continue
			}
			if child.Status != model.Pending || child.Remaining < 1 {
				return errors.New("dag memory: inconsistent dependency state")
			}
			if status == model.Succeeded {
				child.Remaining--
			} else {
				child.Status, child.Error, child.Job = model.Blocked, "dependency did not succeed", queue.Job{}
				run.Terminal++
				todo = append(todo, child.ID)
			}
			if err := tx.inner.Insert("dag_nodes", &child); err != nil {
				return err
			}
		}
	}
	return s.dispatch(ctx, tx, &run)
}

func (s *GraphStore) Cancel(ctx context.Context, id, reason string) error {
	if err := model.ValidateCancel(id, reason); err != nil {
		return err
	}
	return s.base.Transact(ctx, func(raw queue.Transaction) error {
		tx := raw.(*transaction)
		run, err := loadGraph(tx.inner, id)
		if err != nil {
			return err
		}
		nodes, err := graphNodes(tx.inner, id)
		if err != nil {
			return err
		}
		var ids []string
		for _, node := range nodes {
			if node.Status == model.Queued {
				ids = append(ids, node.ID)
			}
		}
		cancelled, err := s.base.CancelJobsInTransaction(tx, ids, reason)
		if err != nil {
			return err
		}
		if len(cancelled) != run.InFlight || len(cancelled) != len(ids) {
			return errors.New("dag memory: inconsistent cancellation")
		}
		for _, node := range nodes {
			if node.Status == model.Pending || node.Status == model.Queued {
				node.Status, node.Error, node.Job = model.Cancelled, reason, queue.Job{}
				if err := tx.inner.Insert("dag_nodes", &node); err != nil {
					return err
				}
			}
		}
		run.Sealed, run.InFlight, run.Terminal = true, 0, run.Count
		return putGraphRun(tx, &run)
	})
}

// Only the queue contract is embedded so optional writes cannot bypass DAG
// terminal accounting.
type graphWorker struct {
	queue.Store
	graph *GraphStore
}

func (s *GraphStore) WorkerStore() queue.Store {
	return graphWorker{Store: s.base, graph: s}
}

func (w graphWorker) Apply(ctx context.Context, job queue.Job, change queue.Transition) error {
	if err := change.Validate(); err != nil {
		return err
	}
	if !change.Complete {
		return w.graph.base.Apply(ctx, job, change)
	}
	composed, err := change.WithTerminalEffect(func(tx queue.Transaction) error {
		return w.graph.finish(ctx, tx, job.ID, model.Succeeded, "")
	})
	if err != nil {
		return err
	}
	return w.graph.base.Apply(ctx, job, composed)
}

func (w graphWorker) Fail(ctx context.Context, job queue.Job, cause error) error {
	if cause == nil {
		return errors.New("dag memory: failure cause required")
	}
	reason := cause.Error()
	if len(reason) > 2048 {
		reason = strings.ToValidUTF8(reason[:2048], "")
	}
	return w.graph.base.FailWithEffect(ctx, job, cause, func(tx queue.Transaction) error {
		return w.graph.finish(ctx, tx, job.ID, model.Failed, reason)
	})
}

func (w graphWorker) ReadySignal() <-chan struct{} { return w.graph.base.ReadySignal() }

func (w graphWorker) SubscribeReady(kind, version string) (func() <-chan struct{}, func()) {
	return w.graph.base.SubscribeReady(kind, version)
}

// ReleaseUnstarted and Advance cannot commit terminal transitions.
func (w graphWorker) ReleaseUnstarted(ctx context.Context, job queue.Job) error {
	return w.graph.base.ReleaseUnstarted(ctx, job)
}

func (w graphWorker) SupportsContinuation() bool { return true }

func (w graphWorker) Advance(ctx context.Context, job queue.Job, change queue.Transition, lease time.Duration) (queue.Job, error) {
	return w.graph.base.Advance(ctx, job, change, lease)
}
