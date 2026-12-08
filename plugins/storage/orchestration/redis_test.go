package orchestration

import . "github.com/liangyt123/stepharbor/src/orchestration"

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	redisqueue "github.com/liangyt123/stepharbor/plugins/storage/redis"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/redis/go-redis/v9"
)

func TestRedisAtomicSpawnAndTerminalJoin(t *testing.T) {
	addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
	if addr == "" {
		t.Skip("requires Redis")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	base := redisqueue.Store{Client: client, Prefix: fmt.Sprintf("join-test-%d", time.Now().UnixNano())}
	s := Redis{Base: base}
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	enqueue := func(id, kind string) queue.Job {
		return queue.Job{ID: id, Kind: kind, Version: "1", Subject: "test", Payload: []byte{0, 255}, ReadyAt: time.Now()}
	}
	must(base.Transact(ctx, func(tx queue.Transaction) error { return base.Enqueue(ctx, tx, enqueue("parent", "parent")) }))
	parents, err := base.Claim(ctx, "parent", "1", 1, time.Minute)
	must(err)
	if len(parents) != 1 {
		t.Fatal("missing parent")
	}
	group := NewGroup("parent", 0, 0, time.Now().Add(time.Minute))
	children := []queue.Job{enqueue(group.ChildID(0), "child"), enqueue(group.ChildID(1), "child")}
	// An existing second child must abort the entire spawn, including the
	// parent checkpoint and the first child's staged creation.
	must(base.Transact(ctx, func(tx queue.Transaction) error { return base.Enqueue(ctx, tx, enqueue(children[1].ID, "collision")) }))
	change := queue.Transition{Wait: group.Wait(), Payload: []byte{0, 128}, Spawn: group.Spawn(children)}
	if err := base.Apply(ctx, parents[0], change); !errors.Is(err, redisqueue.ErrJobExists) {
		t.Fatalf("collision %v", err)
	}
	rows, err := base.Claim(ctx, "child", "1", 2, time.Minute)
	must(err)
	if len(rows) != 0 {
		t.Fatal("partial spawn")
	}
	// New group identity, same still-valid parent lease.
	group = NewGroup("parent", 1, 0, time.Now().Add(time.Minute))
	children = []queue.Job{enqueue(group.ChildID(0), "child"), enqueue(group.ChildID(1), "child")}
	change.Wait, change.Spawn = group.Wait(), group.Spawn(children)
	stale := parents[0]
	stale.Fence++
	if err := base.Apply(ctx, stale, change); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatal(err)
	}
	must(base.Apply(ctx, parents[0], change))
	if err := base.Apply(ctx, parents[0], change); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatal(err)
	}
	if _, err := s.Results(ctx, group); !errors.Is(err, ErrPending) {
		t.Fatal(err)
	}
	rows, err = base.Claim(ctx, "child", "1", 2, time.Minute)
	must(err)
	if len(rows) != 2 {
		t.Fatal(rows)
	}
	child := s.ChildStore()
	must(child.Apply(ctx, rows[0], queue.Transition{Complete: true, Result: []byte{0, 255, 128}}))
	if err := child.Apply(ctx, rows[0], queue.Transition{Complete: true}); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatal(err)
	}
	if _, err := s.Results(ctx, group); !errors.Is(err, ErrPending) {
		t.Fatal(err)
	}
	must(child.Fail(ctx, rows[1], errors.New("failed experiment")))
	receipts, err := s.Results(ctx, group)
	must(err)
	if len(receipts) != 2 {
		t.Fatal(receipts)
	}
	successes, failures := 0, 0
	for _, r := range receipts {
		if r.Failed {
			failures++
		} else {
			successes++
			if string(r.Payload) != string([]byte{0, 255, 128}) {
				t.Fatal("corrupted binary result")
			}
		}
	}
	if successes != 1 || failures != 1 {
		t.Fatal(receipts)
	}
	parents, err = base.Claim(ctx, "parent", "1", 1, time.Minute)
	must(err)
	if len(parents) != 1 {
		t.Fatal("not woken")
	}
	event, err := base.Event(ctx, "parent", group.Key(), group.Deadline)
	must(err)
	if string(event) != "all-terminal" {
		t.Fatal(string(event))
	}
}
