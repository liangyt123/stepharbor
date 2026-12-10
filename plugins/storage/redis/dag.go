package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/dag/model"
	"github.com/liangyt123/stepharbor/src/queue"
)

// GraphStore shares the base queue's script, namespace and lease fences.
type GraphStore struct {
	base                Store
	results             *queue.Wakeup
	runKind, runVersion string
}

var _ dag.RunLeaseStore = (*GraphStore)(nil)

func NewGraphStore(base Store) (*GraphStore, error) {
	if base.Client == nil || strings.TrimSpace(base.Prefix) == "" {
		return nil, errors.New("dag redis: invalid store")
	}
	return &GraphStore{base: base, results: &queue.Wakeup{}}, nil
}

type graphInput struct {
	Name    string   `json:"name"`
	Job     record   `json:"job"`
	Parents []string `json:"parents"`
}

type graphRequest struct {
	Run         string       `json:"run"`
	MaxNodes    int          `json:"max_nodes,omitempty"`
	MaxParallel int          `json:"max_parallel,omitempty"`
	Sealed      bool         `json:"sealed,omitempty"`
	Node        string       `json:"node,omitempty"`
	Reason      string       `json:"reason,omitempty"`
	Nodes       []graphInput `json:"nodes,omitempty"`
	Lease       *record      `json:"run_lease,omitempty"`
	payloads    [][]byte
}

func (s *GraphStore) graphRun(ctx context.Context, op string, req graphRequest) (any, error) {
	v, err := s.base.run(ctx, op, req)
	if err != nil {
		if strings.Contains(err.Error(), "SH_DAG_EXISTS") {
			return nil, model.ErrGraphExists
		}
		if strings.Contains(err.Error(), "SH_DAG_ABSENT") {
			return nil, model.ErrGraphAbsent
		}
		if strings.Contains(err.Error(), "SH_DAG_SEALED") {
			return nil, model.ErrGraphSealed
		}
		return nil, err
	}
	return v, nil
}

func (s *GraphStore) add(ctx context.Context, op string, req graphRequest, nodes []model.NodeSpec) error {
	if err := model.ValidateNodes(req.Run, nodes); err != nil {
		return err
	}
	tx := &storeTx{store: s.base}
	size := 0
	for _, node := range nodes {
		size += len(node.Job.Payload)
		if size > 16<<20 {
			return errors.New("dag redis: append payload exceeds 16 MiB")
		}
		if err := s.base.Enqueue(ctx, tx, node.Job); err != nil {
			return err
		}
		u := tx.updates[len(tx.updates)-1]
		parents := make([]string, 0, len(node.Parents))
		for _, id := range node.Parents {
			parents = append(parents, model.JobID(req.Run, id))
		}
		req.Nodes = append(req.Nodes, graphInput{Name: node.ID, Job: *u.Job, Parents: parents})
		req.payloads = append(req.payloads, u.Payload)
	}
	if op == "dag_create" && req.Sealed && s.runKind != "" && len(runJobID(req.Run)) <= 128 {
		lease := queue.Job{ID: runJobID(req.Run), Subject: req.Run, Kind: s.runKind, Version: s.runVersion, ReadyAt: nodes[0].Job.ReadyAt}
		for _, node := range nodes {
			if node.Job.Subject != req.Run || node.Job.Version != s.runVersion || node.Job.Kind == s.runKind ||
				!strings.HasPrefix(node.Job.Kind, strings.TrimSuffix(s.runKind, "~dag-run")) {
				return errors.New("dag redis: invalid leased node route")
			}
			if node.Job.ReadyAt.Before(lease.ReadyAt) {
				lease.ReadyAt = node.Job.ReadyAt
			}
		}
		if err := s.base.Enqueue(ctx, tx, lease); err != nil {
			return err
		}
		req.Lease = tx.updates[len(tx.updates)-1].Job
	}
	_, err := s.graphRun(ctx, op, req)
	if err == nil {
		s.base.Wakeup.Notify()
	}
	return err
}

func (s *GraphStore) Create(ctx context.Context, spec model.GraphSpec, nodes []model.NodeSpec) error {
	if err := spec.Validate(); err != nil {
		return err
	}
	return s.add(ctx, "dag_create", graphRequest{Run: spec.ID, MaxNodes: spec.MaxNodes, MaxParallel: spec.MaxParallel, Sealed: spec.Sealed}, nodes)
}

func (s *GraphStore) Append(ctx context.Context, run string, nodes []model.NodeSpec) error {
	return s.add(ctx, "dag_append", graphRequest{Run: run}, nodes)
}

func (s *GraphStore) Seal(ctx context.Context, run string) error {
	if !model.ValidID(run) {
		return model.ErrGraphAbsent
	}
	reply, err := s.graphRun(ctx, "dag_seal", graphRequest{Run: run})
	if err == nil {
		s.notifyTerminal(reply)
	}
	return err
}

func (s *GraphStore) notifyTerminal(reply any) {
	// Mutations return "OK" for progress or the canonical graph ID on completion.
	// Graph IDs use lowercase letters, digits, underscores and hyphens.
	if run, ok := reply.(string); ok && run != "OK" {
		s.results.NotifyResult(run)
	}
}

func (s *GraphStore) Snapshot(ctx context.Context, run string) (model.GraphSnapshot, error) {
	snapshot, _, err := s.snapshot(ctx, run, "dag_snapshot")
	return snapshot, err
}

// SnapshotIfDone materializes nodes only when the run is sealed and terminal.
func (s *GraphStore) SnapshotIfDone(ctx context.Context, run string) (model.GraphSnapshot, bool, error) {
	return s.snapshot(ctx, run, "dag_snapshot_if_done")
}

// AwaitGraph uses local commit hints and polls durable state for external writes.
func (s *GraphStore) AwaitGraph(ctx context.Context, run string) (model.GraphSnapshot, error) {
	terminal, release := s.results.SubscribeResult(run)
	defer release()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		snapshot, done, err := s.SnapshotIfDone(ctx, run)
		if err != nil || done {
			return snapshot, err
		}
		select {
		case <-ctx.Done():
			return model.GraphSnapshot{}, ctx.Err()
		case <-terminal:
			terminal = nil
		case <-ticker.C:
		}
	}
}

func (s *GraphStore) snapshot(ctx context.Context, run, op string) (model.GraphSnapshot, bool, error) {
	var out model.GraphSnapshot
	if !model.ValidID(run) {
		return out, false, model.ErrGraphAbsent
	}
	v, err := s.graphRun(ctx, op, graphRequest{Run: run})
	if err != nil {
		return out, false, err
	}
	if op == "dag_snapshot_if_done" && v == int64(0) {
		return out, false, nil
	}
	raw, ok := v.(string)
	if !ok {
		return out, false, fmt.Errorf("dag redis: invalid snapshot %T", v)
	}
	err = json.Unmarshal([]byte(raw), &out)
	return out, out.Done(), err
}

func (s *GraphStore) Parents(ctx context.Context, run, node string) ([]model.ParentRef, error) {
	if !model.ValidID(run) || !model.ValidID(node) {
		return nil, errors.New("dag redis: invalid node identity")
	}
	v, err := s.graphRun(ctx, "dag_parents", graphRequest{Run: run, Node: model.JobID(run, node)})
	if err != nil {
		return nil, err
	}
	raw, ok := v.(string)
	if !ok {
		return nil, fmt.Errorf("dag redis: invalid parent refs %T", v)
	}
	var out []model.ParentRef
	err = json.Unmarshal([]byte(raw), &out)
	return out, err
}

// LoadGraphResults reads canonical DAG node results in caller order.
// Decode each bounded batch before fetching the next one.
func (s *GraphStore) LoadGraphResults(ctx context.Context, ids []string, decode func(int, []byte) error) error {
	const resultsPerRequest = 16
	if decode == nil {
		return errors.New("dag redis: result decoder is required")
	}
	for _, id := range ids {
		if !validText(id, 128) || !strings.HasPrefix(id, "dag:") {
			return errors.New("dag redis: invalid graph job ID")
		}
	}
	offset := 0
	for batch := range slices.Chunk(ids, resultsPerRequest) {
		values, err := s.base.Client.HMGet(ctx, s.base.root()+":results", batch...).Result()
		if err != nil {
			return err
		}
		for i, value := range values {
			raw, ok := value.(string)
			if value == nil || (ok && raw == "") {
				return errors.Join(queue.ErrResultPending, ErrResultMissing)
			}
			if !ok {
				return fmt.Errorf("dag redis: unexpected result type %T", value)
			}
			if err := decode(offset+i, []byte(raw)); err != nil {
				return err
			}
		}
		offset += len(batch)
	}
	return nil
}

// Do not expose the base store's batch, continuation or standalone replay
// methods: each terminal graph transition must traverse the graph script.
type graphWorker struct {
	queue.Store
	graph *GraphStore
}

func (s *GraphStore) WorkerStore() queue.Store { return graphWorker{Store: s.base, graph: s} }

func (w graphWorker) Apply(ctx context.Context, job queue.Job, change queue.Transition) error {
	if !change.Complete || job.ID == runJobID(job.Subject) {
		if change.Spawn != nil {
			return ErrUnsupportedEffect
		}
		return w.graph.base.Apply(ctx, job, change)
	}
	req, err := applyRequest(job, change)
	if err != nil {
		return err
	}
	reply, err := w.graph.base.run(ctx, "dag_apply", req)
	if err == nil {
		w.graph.notifyTerminal(reply)
		w.graph.base.Wakeup.NotifyResult(job.ID)
		w.graph.base.Wakeup.Notify()
	}
	return err
}

func (w graphWorker) Fail(ctx context.Context, job queue.Job, cause error) error {
	if cause == nil {
		return errors.New("dag redis: failure cause required")
	}
	reason := strings.ToValidUTF8(cause.Error(), "")
	if len(reason) > 2048 {
		reason = strings.ToValidUTF8(reason[:2048], "")
	}
	op := "dag_fail"
	if job.ID == runJobID(job.Subject) {
		op = "dag_run_fail"
	}
	reply, err := w.graph.base.updateResult(ctx, op, job, request{Cause: reason})
	if err == nil {
		w.graph.notifyTerminal(reply)
		w.graph.base.Wakeup.Notify()
	}
	return err
}

func (w graphWorker) ReadySignal() <-chan struct{} { return w.graph.base.ReadySignal() }

func (w graphWorker) ReleaseUnstarted(ctx context.Context, job queue.Job) error {
	return w.graph.base.ReleaseUnstarted(ctx, job)
}

func (w graphWorker) RenewBatch(ctx context.Context, jobs []queue.Job, lease time.Duration) []error {
	return w.graph.base.RenewBatch(ctx, jobs, lease)
}

func (s *GraphStore) Cancel(ctx context.Context, run, reason string) error {
	if err := model.ValidateCancel(run, reason); err != nil {
		return err
	}
	_, err := s.graphRun(ctx, "dag_cancel", graphRequest{Run: run, Reason: reason})
	if err == nil {
		s.results.NotifyResult(run)
		s.base.Wakeup.Notify()
	}
	return err
}
