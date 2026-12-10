package redis

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/queue"
)

type batchJoinStore struct {
	JoinStore
	kind, version string
}

var _ orchestration.BatchLeaseBackend = JoinStore{}

func (s JoinStore) WithBatchLease(kind, version string) orchestration.BatchLeaseBackend {
	if s.Base.Client == nil || !validText(kind, 255) || !strings.HasSuffix(kind, ".~join-run") || !validText(version, 128) {
		return nil
	}
	return batchJoinStore{JoinStore: s, kind: kind, version: version}
}

// The unbound store is only used to discover and bind the adapter.
func (s JoinStore) LoadRun(context.Context, queue.Job) (dag.RunState, error) {
	return dag.RunState{}, queue.ErrLeaseLost
}

func (s JoinStore) CheckpointRun(context.Context, queue.Job, int64, []dag.RunCheckpoint) error {
	return queue.ErrLeaseLost
}

func (s batchJoinStore) SpawnTransition(g orchestration.Group, children []queue.Job) orchestration.SpawnPlan {
	plan := s.JoinStore.SpawnTransition(g, children)
	if g.Policy == orchestration.WaitAll {
		plan.Transition.BatchKind = s.kind
	}
	return plan
}

func batchJobID(group string) string { return "join-run:" + group }

func (s batchJoinStore) ownsRoute(lease queue.Job) bool {
	return lease.Fence != 0 && lease.Kind == s.kind && lease.Version == s.version &&
		lease.ID == batchJobID(lease.Subject) && validGroupID(lease.Subject)
}

type leasedRunRequest struct {
	ID       string             `json:"id"`
	Subject  string             `json:"subject"`
	Fence    uint64             `json:"fence"`
	Revision int64              `json:"revision,omitempty"`
	Changes  []leasedCheckpoint `json:"changes,omitempty"`
}

type leasedCheckpoint struct {
	ID        string     `json:"id"`
	Status    dag.Status `json:"status"`
	Remaining int        `json:"remaining,omitempty"`
	Error     string     `json:"error,omitempty"`
	Attempts  int        `json:"attempts"`
	RetryAt   int64      `json:"retry_at,omitempty"`
	result    []byte
}

func runRequest(lease queue.Job, revision int64, changes []dag.RunCheckpoint) leasedRunRequest {
	req := leasedRunRequest{ID: lease.ID, Subject: lease.Subject, Fence: lease.Fence, Revision: revision}
	if len(changes) > 0 {
		req.Changes = make([]leasedCheckpoint, len(changes))
	}
	for i, change := range changes {
		item := leasedCheckpoint{ID: change.JobID, Status: change.Status, Remaining: change.Remaining, Error: change.Error, Attempts: change.Attempts, result: change.Result}
		if !change.RetryAt.IsZero() {
			item.RetryAt = change.RetryAt.UnixMilli()
		}
		req.Changes[i] = item
	}
	return req
}

func parseRunReply(reply any) (dag.RunState, []any, error) {
	var state dag.RunState
	result, ok := reply.([]any)
	if !ok || len(result) != 3 {
		return state, nil, errors.New("queue redis: invalid leased run response")
	}
	parallel, parallelOK := result[0].(int64)
	revision, revisionOK := result[1].(int64)
	rows, rowsOK := result[2].([]any)
	if !parallelOK || parallel < 1 || parallel > 1000 || !revisionOK || revision < 0 || !rowsOK {
		return state, nil, errors.New("queue redis: invalid leased run state")
	}
	state.MaxParallel, state.Revision = int(parallel), revision
	return state, rows, nil
}

func (s batchJoinStore) LoadRun(ctx context.Context, lease queue.Job) (dag.RunState, error) {
	if !s.ownsRoute(lease) {
		return dag.RunState{}, queue.ErrLeaseLost
	}
	reply, err := s.Base.run(ctx, "join_batch_load", runRequest(lease, 0, nil))
	if err != nil {
		return dag.RunState{}, err
	}
	state, rows, err := parseRunReply(reply)
	if err != nil {
		return dag.RunState{}, err
	}
	if len(rows) > state.MaxParallel {
		return dag.RunState{}, errors.New("queue redis: invalid batch member count")
	}
	state.Nodes = make([]dag.RunNode, 0, len(rows))
	for _, item := range rows {
		row, ok := item.([]any)
		if !ok || len(row) != 4 {
			return dag.RunState{}, errors.New("queue redis: invalid batch run member")
		}
		raw, metadataOK := row[0].(string)
		payload, payloadOK := row[1].(string)
		attempts, attemptsOK := row[2].(int64)
		retryAt, retryOK := row[3].(int64)
		if !metadataOK || !payloadOK || !attemptsOK || attempts < 0 || !retryOK {
			return dag.RunState{}, errors.New("queue redis: invalid batch member data")
		}
		var child record
		if err := json.Unmarshal([]byte(raw), &child); err != nil {
			return dag.RunState{}, err
		}
		child.Payload = []byte(payload)
		node := dag.RunNode{ID: child.ID, Job: child.job(), RunCheckpoint: dag.RunCheckpoint{JobID: child.ID, Status: dag.Pending, Attempts: int(attempts)}}
		if retryAt != 0 {
			node.RetryAt = time.UnixMilli(retryAt).UTC()
		}
		state.Nodes = append(state.Nodes, node)
	}
	return state, nil
}

func (s batchJoinStore) CheckpointRun(ctx context.Context, lease queue.Job, revision int64, changes []dag.RunCheckpoint) error {
	if !s.ownsRoute(lease) || revision < 0 {
		return queue.ErrLeaseLost
	}
	// Independent batches have no dependent nodes to add to a checkpoint.
	// Use the executor's default of up to sixteen child attempts per write.
	if len(changes) < 1 || len(changes) > 16 {
		return errors.New("queue redis: invalid batch checkpoint size")
	}
	for _, change := range changes {
		if change.JobID == "" || change.Remaining != 0 || change.Attempts < 1 ||
			(change.Status == dag.Succeeded) != (len(change.Result) > 0) ||
			(change.Status != dag.Pending && change.Status != dag.Succeeded && change.Status != dag.Failed) ||
			(change.Status == dag.Pending) == change.RetryAt.IsZero() {
			return errors.New("queue redis: invalid batch checkpoint")
		}
	}
	reply, err := s.Base.run(ctx, "join_batch_checkpoint", runRequest(lease, revision, changes))
	if err == nil && reply == int64(1) {
		s.Base.Wakeup.Notify()
	}
	return err
}
