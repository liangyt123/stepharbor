// Package dag adapts a bounded, append-only dependency graph to the
// existing durable search and join engine. It owns no worker or storage.
package dag

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"stepharbor/src/dag/model"
	"stepharbor/src/orchestration"
	"stepharbor/src/recovery"
	"stepharbor/src/search"
	"stepharbor/src/workflow"
)

// Node defines a logical task. Dependencies must be declared before their
// dependent, including within an expansion. A node ID is unique per graph.
type Node[Q any] struct {
	ID        string
	Input     Q
	DependsOn []string
}

type Parent[R any] struct {
	ID    string
	Value R
}

// Task is the input to the common child workflow. Parent values are in
// DependsOn order, not in completion order.
type Task[Q, R any] struct {
	ID      string
	Input   Q
	Parents []Parent[R]
}

type Status = model.Status

const (
	Pending   = model.Pending
	Succeeded = model.Succeeded
	Failed    = model.Failed
	Cancelled = model.Cancelled
	Blocked   = model.Blocked
)

type Record[Q, R any] struct {
	Node   Node[Q]
	Status Status
	Value  R
	Error  string
}

type State[Q, R any] struct {
	Nodes []Record[Q, R]
	Done  bool
}

type Result[Q, R any] struct {
	Nodes   []Record[Q, R]
	Status  search.Status
	Waves   int
	Issued  int
	Pending []string
}

type Limits struct {
	MaxNodes    int
	MaxParallel int
	WaveTimeout time.Duration
}

// Expand may append new nodes after a fully joined wave. It must be
// replay-safe and must not mutate either input (including referenced data).
// A failed dependency blocks its descendants; independent nodes still run.
type Expand[Q, R any] func(context.Context, []Record[Q, R], []Record[Q, R]) ([]Node[Q], error)

func Initial[Q, R any](nodes []Node[Q]) State[Q, R] {
	s := State[Q, R]{Nodes: make([]Record[Q, R], len(nodes))}
	for i, n := range nodes {
		s.Nodes[i] = Record[Q, R]{Node: n, Status: Pending}
	}
	return s
}

func Project[Q, R any](s search.State[State[Q, R], Task[Q, R]]) Result[Q, R] {
	r := Result[Q, R]{Nodes: s.Data.Nodes, Status: s.Status, Waves: s.Round, Issued: s.Issued}
	for _, task := range s.Pending {
		r.Pending = append(r.Pending, task.ID)
	}
	return r
}

// index verifies the topological declaration order. This makes cycles,
// missing dependencies, self edges and duplicate edges impossible without
// a separate mutable adjacency store or general-purpose graph scheduler.
func index[Q, R any](nodes []Record[Q, R], max int) (map[string]int, error) {
	if len(nodes) == 0 || len(nodes) > max {
		return nil, errors.New("dag: graph size outside configured bound")
	}
	ids := make(map[string]int, len(nodes))
	for i, row := range nodes {
		n := row.Node
		if n.ID == "" || len(n.ID) > 128 || !utf8.ValidString(n.ID) {
			return nil, errors.New("dag: invalid node ID")
		}
		if _, exists := ids[n.ID]; exists {
			return nil, fmt.Errorf("dag: duplicate node %q", n.ID)
		}
		seen := make(map[string]bool, len(n.DependsOn))
		for _, parent := range n.DependsOn {
			if _, exists := ids[parent]; !exists || seen[parent] {
				return nil, fmt.Errorf("dag: node %q has undeclared, forward or duplicate dependency %q", n.ID, parent)
			}
			seen[parent] = true
		}
		ids[n.ID] = i
	}
	return ids, nil
}

func strategy[Q, R any](limits Limits, expand Expand[Q, R]) search.Strategy[State[Q, R], Task[Q, R], R] {
	return search.Strategy[State[Q, R], Task[Q, R], R]{
		Generate: func(_ context.Context, s State[Q, R], limit int) ([]Task[Q, R], error) {
			ids, err := index(s.Nodes, limits.MaxNodes)
			if err != nil {
				return nil, recovery.Permanent(err)
			}
			ready := make([]Task[Q, R], 0, min(limit, len(s.Nodes)))
			for _, row := range s.Nodes {
				if row.Status != Pending {
					continue
				}
				task := Task[Q, R]{ID: row.Node.ID, Input: row.Node.Input}
				ok := true
				for _, dep := range row.Node.DependsOn {
					parent := s.Nodes[ids[dep]]
					if parent.Status != Succeeded {
						ok = false
						break
					}
					task.Parents = append(task.Parents, Parent[R]{ID: dep, Value: parent.Value})
				}
				if ok {
					ready = append(ready, task)
					if len(ready) == limit {
						break
					}
				}
			}
			if len(ready) == 0 {
				return nil, recovery.Permanent(errors.New("dag: no ready nodes in unfinished graph"))
			}
			return ready, nil
		},
		Update: func(ctx context.Context, s State[Q, R], rows []search.Evaluation[Task[Q, R], R]) (State[Q, R], error) {
			ids, err := index(s.Nodes, limits.MaxNodes)
			if err != nil {
				return s, recovery.Permanent(err)
			}
			// The old checkpoint remains untouched if expansion fails.
			s.Nodes = append([]Record[Q, R](nil), s.Nodes...)
			wave := make([]Record[Q, R], 0, len(rows))
			for _, evaluation := range rows {
				i, exists := ids[evaluation.Candidate.ID]
				if !exists || s.Nodes[i].Status != Pending {
					return s, recovery.Permanent(errors.New("dag: unexpected node receipt"))
				}
				row := &s.Nodes[i]
				switch {
				case evaluation.Cancelled:
					row.Status, row.Error = Cancelled, evaluation.Error
				case evaluation.Failed:
					row.Status, row.Error = Failed, evaluation.Error
				default:
					row.Status, row.Value = Succeeded, evaluation.Value
				}
				wave = append(wave, *row)
			}
			if expand != nil {
				nodes, err := expand(ctx, s.Nodes, wave)
				if err != nil {
					return s, err
				}
				if len(nodes) > limits.MaxNodes-len(s.Nodes) {
					return s, recovery.Permanent(errors.New("dag: expansion exceeds node budget"))
				}
				s.Nodes = append(s.Nodes, Initial[Q, R](nodes).Nodes...)
				ids, err = index(s.Nodes, limits.MaxNodes)
				if err != nil {
					return s, recovery.Permanent(err)
				}
			}
			// A single topological pass propagates failure transitively,
			// including into newly added nodes. Blocked nodes never spawn.
			s.Done = true
			for i := range s.Nodes {
				row := &s.Nodes[i]
				if row.Status != Pending {
					continue
				}
				for _, dep := range row.Node.DependsOn {
					switch s.Nodes[ids[dep]].Status {
					case Failed, Cancelled, Blocked:
						row.Status = Blocked
						row.Error = fmt.Sprintf("dependency %q did not succeed", dep)
					}
					if row.Status == Blocked {
						break
					}
				}
				if row.Status == Pending {
					s.Done = false
				}
			}
			return s, nil
		},
		Stop: func(s State[Q, R]) bool { return s.Done },
	}
}

// Build uses the existing transactional spawn/join and checkpoint path.
// Scheduling is wave-based, not individual edge-triggered dispatch.
func Build[Q, R any](name, version string, limits Limits, expand Expand[Q, R], child *workflow.Plan[Task[Q, R], R], backend orchestration.JoinReader) (*workflow.Plan[search.State[State[Q, R], Task[Q, R]], search.State[State[Q, R], Task[Q, R]]], error) {
	if limits.MaxNodes < 1 || limits.MaxNodes > 1000 || limits.MaxParallel < 1 || limits.MaxParallel > limits.MaxNodes || limits.WaveTimeout <= 0 {
		return nil, errors.New("dag: invalid limits")
	}
	return search.Build(name, version, search.Limits{
		MaxRounds: limits.MaxNodes, MaxPerRound: limits.MaxParallel, MaxCandidates: limits.MaxNodes, RoundTimeout: limits.WaveTimeout,
	}, strategy(limits, expand), child, backend)
}
