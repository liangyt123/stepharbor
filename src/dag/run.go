package dag

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/recovery"
	"github.com/liangyt123/stepharbor/src/scheduler"
)

type RunPolicy struct {
	Resources   *scheduler.Resources
	Recovery    recovery.Policy
	Concurrency int
	Timeout     time.Duration
	OnError     func(error)
}

type RunTask func(context.Context, queue.Job, []Parent[[]byte]) ([]byte, error)

type taskAssignment struct {
	index    int
	attempt  int
	borrowed bool
}

type taskOutcome struct {
	index    int
	borrowed bool
	value    []byte
	err      error
}

// ExecuteRun advances ready tasks from an owned graph lease. A checkpoint
// includes all changed predecessors of its results. Until it commits, a
// takeover may repeat those replay-safe computations.
func ExecuteRun(ctx context.Context, store RunStorage, lease queue.Job, policy RunPolicy, task RunTask) (queue.Transition, error) {
	if policy.Resources == nil || policy.Concurrency < 1 || policy.Timeout <= 0 || task == nil {
		return queue.Transition{}, errors.New("dag: invalid leased run worker")
	}
	var change queue.Transition
	run := func() error {
		var err error
		change, err = executeRun(scheduler.WithScope(ctx, nil), store, lease, policy, task)
		return err
	}
	if park := scheduler.Wait(ctx, scheduler.PhaseBatch); park != nil {
		err := park(run)
		return change, err
	}
	err := run()
	return change, err
}

func executeRun(ctx context.Context, store RunStorage, lease queue.Job, policy RunPolicy, task RunTask) (queue.Transition, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var state RunState
	if err := policy.Resources.Database(ctx, func() error {
		var err error
		state, err = store.LoadRun(ctx, lease)
		return err
	}); err != nil {
		return queue.Transition{}, err
	}
	nodes := state.Nodes
	children := make([][]int, len(nodes))
	ready := make([]int, 0, len(nodes))
	retrying := make(map[int]time.Time)
	left := 0
	for i, node := range nodes {
		for _, parent := range node.Parents {
			children[parent] = append(children[parent], i)
		}
		if node.Status != Pending {
			continue
		}
		left++
		if node.Remaining == 0 {
			if when := taskReadyAt(node); when.After(time.Now()) {
				retrying[i] = when
			} else {
				ready = append(ready, i)
			}
		}
	}
	parallel := min(state.MaxParallel, policy.Concurrency)
	if parallel < 1 {
		return queue.Transition{}, errors.New("dag: invalid run capacity")
	}
	checkpointOutcomes := state.CheckpointOutcomes
	if checkpointOutcomes <= 0 {
		checkpointOutcomes = 16
	}
	const checkpointInterval = 4 * time.Millisecond
	turnEnds := time.Now().Add(time.Second)
	completed := make(chan taskOutcome, parallel)
	var dirty []int
	changed := make([]bool, len(nodes))
	var flushAt time.Time
	mark := func(i int) {
		if !changed[i] {
			changed[i] = true
			dirty = append(dirty, i)
		}
		if flushAt.IsZero() {
			flushAt = time.Now().Add(checkpointInterval)
		}
	}
	var outcomes, resultBytes int
	var failures []error
	flush := func() error {
		if len(dirty) == 0 {
			return nil
		}
		batch := make([]RunCheckpoint, len(dirty))
		for j, i := range dirty {
			batch[j] = nodes[i].RunCheckpoint
			changed[i] = false
		}
		dirty = dirty[:0]
		flushAt = time.Time{}
		outcomes, resultBytes = 0, 0
		if err := policy.Resources.Database(ctx, func() error { return store.CheckpointRun(ctx, lease, state.Revision, batch) }); err != nil {
			return err
		}
		state.Revision++
		for _, failure := range failures {
			policy.OnError(failure)
		}
		failures = failures[:0]
		return nil
	}
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	assignments := make(chan taskAssignment, parallel)
	var runners sync.WaitGroup
	var inFlight, runnerCount int
	runAssignments := func() {
		for item := range assignments {
			// Dispatch publishes the task's attempt and its successful parents'
			// results. Only the coordinator changes node state after outcomes.
			node := &nodes[item.index]
			job := node.Job
			job.Attempt = item.attempt
			parents := make([]Parent[[]byte], len(node.Parents))
			for j, parent := range node.Parents {
				parents[j] = Parent[[]byte]{ID: nodes[parent].ID, Value: nodes[parent].Result}
			}
			runTask(ctx, policy, task, job, parents, item.index, item.borrowed, completed)
		}
	}
	defer func() {
		cancel()
		close(assignments)
		for ; inFlight > 0; inFlight-- {
			<-completed
		}
		runners.Wait()
	}()
	borrowed := false
	dispatch := func(usesLease bool) {
		borrowed = true
		i := ready[0]
		ready = ready[1:]
		if inFlight == runnerCount {
			runnerCount++
			runners.Go(runAssignments)
		}
		assignments <- taskAssignment{index: i, attempt: nodes[i].Attempts + 1, borrowed: usesLease}
		inFlight++
	}
	for {
		now := time.Now()
		if ctx.Err() != nil {
			return queue.Transition{}, ctx.Err()
		}
		var retryAt time.Time
		for i, when := range retrying {
			if !when.After(now) {
				ready = append(ready, i)
				delete(retrying, i)
			} else if retryAt.IsZero() || when.Before(retryAt) {
				retryAt = when
			}
		}
		yield := !now.Before(turnEnds)
		if outcomes >= checkpointOutcomes || resultBytes >= 1<<20 || !flushAt.IsZero() && !now.Before(flushAt) {
			if err := flush(); err != nil {
				return queue.Transition{}, err
			}
		}
		var livePermits <-chan struct{}
		for !yield && len(ready) > 0 && inFlight < parallel {
			usesLease := !borrowed
			if !usesLease && !policy.Resources.TryReserve() {
				livePermits = policy.Resources.LivePermits()
				break
			}
			dispatch(usesLease)
		}
		if inFlight == 0 {
			if err := flush(); err != nil {
				return queue.Transition{}, err
			}
			switch {
			case left == 0:
				return queue.Transition{Complete: true}, nil
			case len(ready) > 0:
				return queue.Transition{Next: lease.Kind, KeepPayload: true}, nil
			case !retryAt.IsZero():
				return queue.Transition{Wait: &queue.Wait{Key: "dag-run-retry", Deadline: retryAt}, KeepPayload: true}, nil
			default:
				return queue.Transition{}, errors.New("dag: run stalled with unresolved dependencies")
			}
		}
		var tick <-chan time.Time
		wakeAt := flushAt
		if !yield && !retryAt.IsZero() && (wakeAt.IsZero() || retryAt.Before(wakeAt)) {
			wakeAt = retryAt
		}
		if !wakeAt.IsZero() {
			timer.Reset(time.Until(wakeAt))
			tick = timer.C
		}
		select {
		case <-ctx.Done():
			return queue.Transition{}, ctx.Err()
		case <-livePermits:
			if ctx.Err() != nil || !time.Now().Before(turnEnds) {
				policy.Resources.Release()
			} else {
				dispatch(false)
			}
		case <-tick:
		case out := <-completed:
			inFlight--
			if out.borrowed {
				borrowed = false
			}
			i := out.index
			node := &nodes[i]
			node.Attempts++
			node.RetryAt = time.Time{}
			mark(i)
			outcomes++
			if out.err != nil {
				decision := policy.Recovery.Decide(node.Attempts, out.err, time.Now())
				if !decision.Fail {
					node.RetryAt = decision.RetryAt
					retrying[i] = decision.RetryAt
					break
				}
				node.Status, node.Error = Failed, RunFailureReason(out.err)
				if policy.OnError != nil {
					failures = append(failures, out.err)
				}
				left -= 1 + blockRunDescendants(i, nodes, children, mark)
			} else {
				node.Status, node.Result = Succeeded, out.value
				left--
				resultBytes += len(out.value)
				for _, child := range children[i] {
					if nodes[child].Status != Pending {
						continue
					}
					nodes[child].Remaining--
					mark(child)
					if nodes[child].Remaining == 0 {
						if when := taskReadyAt(nodes[child]); when.After(time.Now()) {
							retrying[child] = when
						} else {
							ready = append(ready, child)
						}
					}
				}
			}
		}
		timer.Stop()
	}
}

func taskReadyAt(node RunNode) time.Time {
	if node.Job.ReadyAt.After(node.RetryAt) {
		return node.Job.ReadyAt
	}
	return node.RetryAt
}

func runTask(ctx context.Context, policy RunPolicy, task RunTask, job queue.Job, parents []Parent[[]byte], i int, borrowed bool, done chan<- taskOutcome) {
	ctx, cancel := context.WithTimeout(ctx, policy.Timeout)
	defer cancel()
	out := taskOutcome{index: i, borrowed: borrowed}
	scope, ok := policy.Resources.Enter(ctx)
	if ok {
		out.value, out.err = task(scheduler.WithScope(ctx, scope), job, parents)
		scope.Leave()
	} else {
		out.err = ctx.Err()
	}
	if out.err == nil && len(out.value) == 0 {
		out.err = recovery.Permanent(errors.New("dag: task produced no durable result"))
	}
	if !borrowed {
		policy.Resources.Release()
	}
	done <- out
}

func blockRunDescendants(from int, nodes []RunNode, children [][]int, mark func(int)) int {
	todo := []int{from}
	blocked := 0
	for len(todo) > 0 {
		i := todo[0]
		todo = todo[1:]
		for _, child := range children[i] {
			if nodes[child].Status == Pending {
				nodes[child].Status, nodes[child].Error = Blocked, "dependency did not succeed"
				mark(child)
				todo = append(todo, child)
				blocked++
			}
		}
	}
	return blocked
}

func RunFailureReason(err error) string {
	reason := err.Error()
	return strings.ToValidUTF8(reason[:min(len(reason), 2048)], "")
}
