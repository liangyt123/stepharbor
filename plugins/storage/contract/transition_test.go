package queue_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
)

func testTransitionInvariants(t *testing.T, store contractStore) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	const id = "transition-contract"
	requireOK(t, store.Transact(ctx, func(tx queue.Transaction) error {
		return store.Enqueue(ctx, tx, queue.Job{ID: id, Kind: "transition.first", Version: "1", Subject: "test", ReadyAt: time.Now().UTC(), Payload: []byte("first")})
	}))
	claim := func(kind string) queue.Job {
		t.Helper()
		jobs, err := store.Claim(ctx, kind, "1", 1, time.Minute)
		requireOK(t, err)
		if len(jobs) != 1 || jobs[0].ID != id {
			t.Fatalf("claim %s: %+v", kind, jobs)
		}
		return jobs[0]
	}
	inspect := func(state queue.JobState, generation uint64) queue.JobStatus {
		t.Helper()
		got, err := store.(queue.JobInspector).InspectJob(ctx, id)
		requireOK(t, err)
		if got.State != state || got.Generation != generation {
			t.Fatalf("state=%s generation=%d; want %s/%d", got.State, got.Generation, state, generation)
		}
		return got
	}
	first := claim("transition.first")
	inspect(queue.JobRunning, first.Generation)
	if err := store.Apply(ctx, first, queue.Transition{Next: "transition.second", Complete: true}); err == nil {
		t.Fatal("invalid transition accepted")
	}
	inspect(queue.JobRunning, first.Generation)
	requireOK(t, store.Apply(ctx, first, queue.Transition{Next: "transition.second", KeepPayload: true, Payload: first.Payload}))
	inspect(queue.JobReady, first.Generation+1)
	second := claim("transition.second")
	if second.Fence <= first.Fence || second.Attempt != 1 || string(second.Payload) != "first" {
		t.Fatalf("next checkpoint: %+v", second)
	}
	if err := store.Apply(ctx, first, queue.Transition{Complete: true}); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("stale lease: %v", err)
	}
	inspect(queue.JobRunning, second.Generation)
	requireOK(t, store.Retry(ctx, second, time.Now().UTC().Add(-time.Second), errors.New("retry")))
	inspect(queue.JobReady, second.Generation)
	third := claim("transition.second")
	if third.Attempt != second.Attempt+1 || third.Fence <= second.Fence {
		t.Fatalf("retry lease: %+v", third)
	}
	requireOK(t, store.Apply(ctx, third, queue.Transition{Complete: true, Result: []byte("done")}))
	inspect(queue.JobDone, third.Generation)
	var result string
	requireOK(t, store.LoadResult(ctx, id, &result, func(raw []byte, target any) error {
		*target.(*string) = string(raw)
		return nil
	}))
	if result != "done" {
		t.Fatalf("result: %q", result)
	}
	if err := store.Renew(ctx, third, time.Minute); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("terminal lease renewal: %v", err)
	}
}
