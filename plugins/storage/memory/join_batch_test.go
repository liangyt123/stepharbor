package memory

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestJoinBatchIsolatesInvalidAndStaleCompletions(t *testing.T) {
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	store, err := New()
	must(err)
	join := store.Joins()
	worker := join.ChildStore().(joinWorker)
	job := func(id, kind string) queue.Job {
		return queue.Job{ID: id, Kind: kind, Version: "1", Subject: id, ReadyAt: time.Now()}
	}
	must(store.Transact(ctx, func(tx queue.Transaction) error {
		if err := store.Enqueue(ctx, tx, job("parent", "parent")); err != nil {
			return err
		}
		return store.Enqueue(ctx, tx, job("orphan", "child"))
	}))
	parents, err := store.Claim(ctx, "parent", "1", 1, time.Minute)
	must(err)
	if len(parents) != 1 {
		t.Fatal(parents)
	}
	group := orchestration.NewGroup("parent", 0, 0, time.Now().Add(time.Minute))
	a, b := group.ChildID(0), group.ChildID(1)
	must(store.Apply(ctx, parents[0], queue.Transition{
		Wait: group.Wait(), Effect: orchestration.SpawnEffect(join, group, []queue.Job{job(a, "child"), job(b, "child")}),
	}))
	children, err := worker.Claim(ctx, "child", "1", 3, time.Minute)
	must(err)
	if len(children) != 3 {
		t.Fatal(children)
	}
	byID := make(map[string]queue.Job, len(children))
	for _, child := range children {
		byID[child.ID] = child
	}
	must(store.Retry(ctx, byID[a], time.Now(), errors.New("retry")))
	item := func(id string) queue.ApplyItem {
		return queue.ApplyItem{Job: byID[id], Transition: queue.Transition{Complete: true, Result: []byte(id)}}
	}
	errs := worker.ApplyBatch(ctx, []queue.ApplyItem{item(a), item(b), item("orphan")})
	if !errors.Is(errs[0], queue.ErrLeaseLost) || errs[1] != nil || errs[2] == nil {
		t.Fatal(errs)
	}
	ready, err := worker.Claim(ctx, "child", "1", 1, time.Minute)
	must(err)
	if len(ready) != 1 || ready[0].ID != a {
		t.Fatal(ready)
	}
	byID[a] = ready[0]
	must(worker.ApplyBatch(ctx, []queue.ApplyItem{item(a)})[0])
	results, err := join.Results(ctx, group)
	must(err)
	if len(results) != 2 || string(results[0].Payload) != a || string(results[1].Payload) != b {
		t.Fatal(results)
	}
	parents, err = store.Claim(ctx, "parent", "1", 1, time.Minute)
	must(err)
	if len(parents) != 1 || parents[0].WaitKey != group.Key() {
		t.Fatal(parents)
	}
}
