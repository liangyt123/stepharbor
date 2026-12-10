package redis

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/dag/model"
	"github.com/liangyt123/stepharbor/src/queue"
)

func (s *GraphStore) WithRunLease(kind, version string) dag.RunLeaseStore {
	if !validText(version, 128) || !validText(kind, 255) || !strings.HasSuffix(kind, ".~dag-run") {
		return nil
	}
	bound := *s
	bound.runKind, bound.runVersion = kind, version
	return &bound
}

func runJobID(run string) string { return "dag-run:" + run }

func (s *GraphStore) ownsRun(lease queue.Job) bool {
	return lease.Fence != 0 && model.ValidID(lease.Subject) && lease.ID == runJobID(lease.Subject) &&
		lease.Kind == s.runKind && lease.Version == s.runVersion
}

func (s *GraphStore) LoadRun(ctx context.Context, lease queue.Job) (dag.RunState, error) {
	if !s.ownsRun(lease) {
		return dag.RunState{}, queue.ErrLeaseLost
	}
	reply, err := s.base.run(ctx, "dag_run_load", runRequest(lease, 0, nil))
	if err != nil {
		return dag.RunState{}, err
	}
	state, rows, err := parseRunReply(reply)
	if err != nil {
		return dag.RunState{}, err
	}
	if len(rows) == 0 || len(rows) > 1000 {
		return dag.RunState{}, errors.New("dag redis: invalid leased node count")
	}
	state.Nodes = make([]dag.RunNode, len(rows))
	positions := make(map[string]int, len(rows))
	for i, item := range rows {
		row, ok := item.([]any)
		if !ok || len(row) != 4 {
			return dag.RunState{}, errors.New("dag redis: invalid leased node row")
		}
		raw, metadataOK := row[0].(string)
		input, inputOK := row[1].(string)
		output, outputOK := row[2].(string)
		parents, parentsOK := row[3].(string)
		if !metadataOK || !parentsOK {
			return dag.RunState{}, errors.New("dag redis: invalid leased node data")
		}
		var stored struct {
			ID, Name, Run string
			Job           record
			Status        dag.Status
			Remaining     int
			Attempts      int
			RetryAt       int64 `json:"retry_at"`
		}
		if err := json.Unmarshal([]byte(raw), &stored); err != nil {
			return dag.RunState{}, err
		}
		_, duplicate := positions[stored.ID]
		if stored.Run != lease.Subject || !model.ValidID(stored.Name) || duplicate ||
			model.JobID(lease.Subject, stored.Name) != stored.ID {
			return dag.RunState{}, errors.New("dag redis: invalid leased node")
		}
		if (stored.Status == dag.Succeeded && (!outputOK || output == "")) || (stored.Status == dag.Pending && !inputOK) {
			return dag.RunState{}, errors.New("dag redis: missing leased node checkpoint")
		}
		node := &state.Nodes[i]
		node.ID = stored.Name
		node.RunCheckpoint = dag.RunCheckpoint{JobID: stored.ID, Status: stored.Status,
			Remaining: stored.Remaining, Result: []byte(output), Attempts: stored.Attempts}
		if stored.RetryAt != 0 {
			node.RetryAt = time.UnixMilli(stored.RetryAt).UTC()
		}
		if stored.Status == dag.Pending {
			stored.Job.Payload = []byte(input)
			node.Job = stored.Job.job()
			if node.Job.ID != stored.ID || node.Job.Subject != lease.Subject {
				return dag.RunState{}, errors.New("dag redis: invalid leased node identity")
			}
			var refs []string
			// Redis cjson serializes its empty Lua table as an object.
			if parents != "{}" {
				if err := json.Unmarshal([]byte(parents), &refs); err != nil {
					return dag.RunState{}, err
				}
			}
			node.Parents = make([]int, 0, len(refs))
			for _, id := range refs {
				pos, ok := positions[id]
				if !ok || pos >= i {
					return dag.RunState{}, errors.New("dag redis: invalid leased dependency")
				}
				node.Parents = append(node.Parents, pos)
			}
		}
		positions[stored.ID] = i
	}
	return state, nil
}

func (s *GraphStore) CheckpointRun(ctx context.Context, lease queue.Job, revision int64, changes []dag.RunCheckpoint) error {
	if !s.ownsRun(lease) || revision < 0 {
		return queue.ErrLeaseLost
	}
	if len(changes) == 0 || len(changes) > 1000 {
		return errors.New("dag redis: invalid checkpoint size")
	}
	seen := make(map[string]struct{}, len(changes))
	for _, change := range changes {
		_, duplicate := seen[change.JobID]
		if duplicate || change.JobID == "" || change.Remaining < 0 || change.Attempts < 0 ||
			(change.Status == dag.Succeeded) != (len(change.Result) > 0) {
			return errors.New("dag redis: invalid leased node checkpoint")
		}
		switch change.Status {
		case dag.Pending, dag.Succeeded, dag.Failed, dag.Blocked:
		default:
			return errors.New("dag redis: invalid leased node status")
		}
		seen[change.JobID] = struct{}{}
	}
	reply, err := s.base.run(ctx, "dag_run_checkpoint", runRequest(lease, revision, changes))
	if err == nil {
		s.notifyTerminal(reply)
	}
	return err
}
