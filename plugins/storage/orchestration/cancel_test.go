package orchestration

import . "github.com/liangyt123/stepharbor/src/orchestration"

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	redisqueue "github.com/liangyt123/stepharbor/plugins/storage/redis"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/redis/go-redis/v9"
)

func TestScopeCancellation(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			var base queue.Store
			var events queue.Events
			var children queue.Store
			var scopes ScopeStore
			var attach func(Group, []queue.Job, *queue.Transition)
			if backend == "redis" {
				addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
				if addr == "" {
					t.Skip("requires Redis")
				}
				client := redis.NewClient(&redis.Options{Addr: addr})
				defer client.Close()
				s := redisqueue.Store{Client: client, Prefix: fmt.Sprintf("cancel-%d", time.Now().UnixNano())}
				o := Redis{Base: s}
				base, events, children, scopes = s, s, o.ChildStore(), o
				attach = func(g Group, j []queue.Job, c *queue.Transition) { c.Spawn = g.Spawn(j) }
			} else {
				db := scenariotest.Open(t, backend, "cancel_jobs", "cancel_events", "cancel_results", "cancel_groups", "cancel_children")
				s := gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: "cancel_jobs", Events: "cancel_events", Results: "cancel_results"}}
				o, err := NewSQL(s, "cancel")
				if err != nil {
					t.Fatal(err)
				}
				if err := o.EnsureTables(context.Background()); err != nil {
					t.Fatal(err)
				}
				base, events, children, scopes = s, s, o.ChildStore(), o
				attach = func(g Group, j []queue.Job, c *queue.Transition) { c.Effect = SpawnEffect(o, g, j) }
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			job := func(id, kind string) queue.Job {
				return queue.Job{ID: id, Kind: kind, Version: "1", Subject: "test", Payload: []byte("0"), ReadyAt: time.Now()}
			}
			must(base.Transact(ctx, func(tx queue.Transaction) error { return base.Enqueue(ctx, tx, job("parent", "parent")) }))
			p, err := base.Claim(ctx, "parent", "1", 1, time.Minute)
			must(err)
			if len(p) != 1 {
				t.Fatal("missing parent")
			}
			g := NewGroup("parent", 0, 0, time.Now().Add(time.Minute))
			jobs := []queue.Job{job(g.ChildID(0), "child"), job(g.ChildID(1), "child"), job(g.ChildID(2), "child")}
			change := queue.Transition{Wait: g.Wait(), Payload: []byte("0")}
			attach(g, jobs, &change)
			must(base.Apply(ctx, p[0], change))
			claimed, err := children.Claim(ctx, "child", "1", 2, time.Minute)
			must(err)
			if len(claimed) != 2 {
				t.Fatal("expected two claimed children")
			}
			must(children.Apply(ctx, claimed[0], queue.Transition{Complete: true, Result: []byte("7")}))
			scope := Scope{Group: g}
			n, err := scope.Cancel(ctx, scopes, "operator cancelled")
			must(err)
			if n != 2 {
				t.Fatalf("cancelled=%d want 2", n)
			}
			n, err = scope.Cancel(ctx, scopes, "another reason")
			must(err)
			if n != 0 {
				t.Fatal("duplicate cancellation changed state")
			}
			if err := children.Apply(ctx, claimed[1], queue.Transition{Complete: true, Result: []byte("9")}); !errors.Is(err, queue.ErrLeaseLost) {
				t.Fatalf("stale completion %v", err)
			}
			if err := children.Renew(ctx, claimed[1], time.Minute); !errors.Is(err, queue.ErrLeaseLost) {
				t.Fatalf("stale renewal %v", err)
			}
			more, err := children.Claim(ctx, "child", "1", 3, time.Minute)
			must(err)
			if len(more) != 0 {
				t.Fatal("cancelled child was claimed")
			}
			receipts, err := scopes.Results(ctx, g)
			must(err)
			if len(receipts) != 3 {
				t.Fatal(receipts)
			}
			success, cancelled := 0, 0
			for _, r := range receipts {
				if r.Cancelled {
					cancelled++
					if !r.Failed || r.Error != "operator cancelled" {
						t.Fatal(r)
					}
				} else {
					success++
					if r.Failed || string(r.Payload) != "7" {
						t.Fatal(r)
					}
				}
			}
			if success != 1 || cancelled != 2 {
				t.Fatal(receipts)
			}
			p, err = base.Claim(ctx, "parent", "1", 1, time.Minute)
			must(err)
			if len(p) != 1 {
				t.Fatal("parent not woken")
			}
			event, err := events.Event(ctx, "parent", g.Key(), g.Deadline)
			must(err)
			if string(event) != "all-terminal" {
				t.Fatal(string(event))
			}
		})
	}
}
