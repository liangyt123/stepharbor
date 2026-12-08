package orchestration

import . "github.com/liangyt123/stepharbor/src/orchestration"

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	redisqueue "github.com/liangyt123/stepharbor/plugins/storage/redis"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/redis/go-redis/v9"
)

func TestRedisChildCompletionBatch(t *testing.T) {
	addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
	if addr == "" {
		t.Skip("requires Redis")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	base := redisqueue.Store{Client: client, Prefix: fmt.Sprintf("batch-child-%d", time.Now().UnixNano())}
	s := Redis{Base: base}
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	n := scenariotest.Size(100, 1000)
	job := func(id, kind string) queue.Job {
		return queue.Job{ID: id, Kind: kind, Version: "1", Subject: "test", Payload: []byte("0"), ReadyAt: time.Now()}
	}
	must(base.Transact(ctx, func(tx queue.Transaction) error { return base.Enqueue(ctx, tx, job("parent", "parent")) }))
	parents, err := base.Claim(ctx, "parent", "1", 1, time.Minute)
	must(err)
	if len(parents) != 1 {
		t.Fatal("missing parent")
	}
	g := NewGroup("parent", 0, 0, time.Now().Add(time.Minute))
	g.Policy = WaitQuorum
	g.Quorum = 2
	jobs := make([]queue.Job, n)
	for i := range jobs {
		jobs[i] = job(g.ChildID(i), "child")
	}
	must(base.Apply(ctx, parents[0], queue.Transition{Wait: g.Wait(), Payload: []byte("0"), Spawn: g.Spawn(jobs)}))
	children := s.ChildStore()
	cs, err := children.Claim(ctx, "child", "1", n, time.Minute)
	must(err)
	if len(cs) != n {
		t.Fatal(len(cs))
	}
	byID := map[string]queue.Job{}
	for _, j := range cs {
		byID[j.ID] = j
	}
	item := func(j queue.Job) queue.ApplyItem {
		return queue.ApplyItem{Job: j, Transition: queue.Transition{Complete: true, Result: []byte(j.ID)}}
	}
	stale := byID[g.ChildID(0)]
	stale.Fence++
	first := []queue.ApplyItem{item(stale), item(byID[g.ChildID(2)]), item(byID[g.ChildID(1)])}
	got := children.ApplyBatch(ctx, first)
	if len(got) != 3 || !errors.Is(got[0], queue.ErrLeaseLost) || got[1] != nil || got[2] != nil {
		t.Fatal(got)
	}
	decision, err := s.Decision(ctx, g)
	must(err)
	if !decision.Satisfied || len(decision.Receipts) != 2 || decision.Receipts[0].Index != 1 || decision.Receipts[1].Index != 2 {
		t.Fatal(decision)
	}
	// Repeated IDs cannot be reordered across pipeline chunks.
	got = children.ApplyBatch(ctx, []queue.ApplyItem{item(byID[g.ChildID(0)]), item(byID[g.ChildID(0)])})
	if len(got) != 2 || got[0] != nil || !errors.Is(got[1], queue.ErrLeaseLost) {
		t.Fatal(got)
	}
	start := time.Now()
	for i := 3; i < n; i += 64 {
		end := min(i+64, n)
		batch := make([]queue.ApplyItem, 0, end-i)
		for k := i; k < end; k++ {
			batch = append(batch, item(byID[g.ChildID(k)]))
		}
		for _, e := range children.ApplyBatch(ctx, batch) {
			must(e)
		}
	}
	elapsed := time.Since(start)
	rows, err := s.Results(ctx, g)
	must(err)
	if len(rows) != n {
		t.Fatal(len(rows))
	}
	for i, r := range rows {
		if r.Index != i || r.Failed || string(r.Payload) != g.ChildID(i) {
			t.Fatal(r)
		}
	}
	after, err := s.Decision(ctx, g)
	must(err)
	if !reflect.DeepEqual(decision, after) {
		t.Fatal("decision changed")
	}
	parents, err = base.Claim(ctx, "parent", "1", 1, time.Minute)
	must(err)
	if len(parents) != 1 {
		t.Fatal("missing wakeup")
	}
	event, err := base.Event(ctx, "parent", g.Key(), g.Deadline)
	must(err)
	if string(event) != "join-ready" {
		t.Fatal(string(event))
	}
	t.Logf("SCENARIO_REPORT scenario=redis-child-complete-batch children=%d measured=%d elapsed=%s completions_per_second=%.2f", n, n-3, elapsed, float64(n-3)/elapsed.Seconds())
}
