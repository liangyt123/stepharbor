package orchestration

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"stepharbor/internal/scenariotest"
	"stepharbor/src/queue"
	gormqueue "stepharbor/src/queue/gorm"
	redisqueue "stepharbor/src/queue/redis"
)

type treeTestQueue interface {
	queue.Store
	queue.JobInspector
}

func TestTreeCancellationIntegration(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			prefix := fmt.Sprintf("tree_%d", time.Now().UnixNano())
			if backend == "redis" {
				addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
				if addr == "" {
					t.Skip("requires Redis")
				}
				client := redis.NewClient(&redis.Options{Addr: addr})
				defer client.Close()
				base := redisqueue.Store{Client: client, Prefix: prefix}
				s := Redis{Base: base}
				testTreeCancellation(t, ctx, base, s.ChildStore(), s, func(g Group, jobs []queue.Job) queue.Transition {
					return queue.Transition{Wait: g.Wait(), Payload: []byte("0"), Spawn: g.Spawn(jobs)}
				})
				return
			}
			db := scenariotest.Open(t, backend)
			base := gormqueue.Store{DB: db}
			s, err := NewSQL(base, prefix)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.EnsureTables(ctx); err != nil {
				t.Fatal(err)
			}
			testTreeCancellation(t, ctx, base, s.ChildStore(), s, func(g Group, jobs []queue.Job) queue.Transition {
				return queue.Transition{Wait: g.Wait(), Payload: []byte("0"), Effect: SpawnEffect(s, g, jobs)}
			})
		})
	}
}

func testTreeCancellation(t *testing.T, ctx context.Context, base treeTestQueue, child queue.Store, store treeIntentStore, spawn func(Group, []queue.Job) queue.Transition) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	job := func(id, kind string) queue.Job {
		return queue.Job{ID: id, Kind: kind, Version: "1", Subject: "tree", Payload: []byte("0"), ReadyAt: time.Now().Add(-time.Second)}
	}
	claim := func(kind string) queue.Job {
		t.Helper()
		rows, err := base.Claim(ctx, kind, "1", 1, time.Minute)
		must(err)
		if len(rows) != 1 {
			t.Fatalf("missing %s: %v", kind, rows)
		}
		return rows[0]
	}
	must(base.Transact(ctx, func(tx queue.Transaction) error {
		return base.Enqueue(ctx, tx, job("root", "root"))
	}))
	root := claim("root")
	g1 := NewGroup(root.ID, 0, 0, time.Now().Add(time.Minute))
	must(base.Apply(ctx, root, spawn(g1, []queue.Job{job(g1.ChildID(0), "branch"), job(g1.ChildID(1), "success")})))
	branch := claim("branch")
	success := claim("success")
	must(child.Apply(ctx, success, queue.Transition{Complete: true, Result: []byte("7")}))
	g2 := NewGroup(branch.ID, 0, 0, time.Now().Add(time.Minute))
	must(child.Apply(ctx, branch, spawn(g2, []queue.Job{job(g2.ChildID(0), "nested")})))
	nested := claim("nested")
	g3 := NewGroup(nested.ID, 0, 0, time.Now().Add(time.Minute))
	must(child.Apply(ctx, nested, spawn(g3, []queue.Job{job(g3.ChildID(0), "leaf")})))
	leaf := claim("leaf")

	// Simulate an interruption after the durable intent and one group commit.
	intent, err := store.beginTreeCancellation(ctx, root.ID, root.Kind, root.Version, "operator")
	must(err)
	if intent.Finished {
		t.Fatal("premature completion")
	}
	_, err = store.Cancel(ctx, g1, intent.Reason)
	must(err)
	// A new recovery loop must finish the remaining descendants.
	recoveryCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		recoverTrees(recoveryCtx, store, nil)
	}()
	defer func() { stop(); <-done }()
	for {
		rows, err := store.pendingTreeCancellations(ctx, "")
		must(err)
		if len(rows) == 0 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	for _, id := range []string{root.ID, branch.ID, nested.ID, leaf.ID} {
		status, err := base.InspectJob(ctx, id)
		must(err)
		if status.State != queue.JobCancelled || status.LastError != "operator" {
			t.Fatalf("unexpected status: %+v", status)
		}
	}
	status, err := base.InspectJob(ctx, success.ID)
	must(err)
	if status.State != queue.JobDone {
		t.Fatal(status)
	}
	if err := child.Apply(ctx, leaf, queue.Transition{Complete: true}); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("stale leaf lease: %v", err)
	}
	must(cancelTree(ctx, store, root.ID, root.Kind, root.Version, "duplicate"))
	status, err = base.InspectJob(ctx, root.ID)
	must(err)
	if status.LastError != "operator" {
		t.Fatal(status)
	}
}
