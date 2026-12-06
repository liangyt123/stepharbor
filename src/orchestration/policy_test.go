package orchestration

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"stepharbor/internal/scenariotest"
	"stepharbor/src/queue"
	gormqueue "stepharbor/src/queue/gorm"
	redisqueue "stepharbor/src/queue/redis"
)

type policyBackend interface {
	ScopeStore
	DecisionReader
	ReceiptReader
}

func TestJoinPolicies(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			var base queue.Store
			var events queue.Events
			var children queue.Store
			var groups policyBackend
			var attach func(Group, []queue.Job, *queue.Transition)
			if backend == "redis" {
				addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
				if addr == "" {
					t.Skip("requires Redis")
				}
				client := redis.NewClient(&redis.Options{Addr: addr})
				defer client.Close()
				s := redisqueue.Store{Client: client, Prefix: fmt.Sprintf("policy-%d", time.Now().UnixNano())}
				o := Redis{Base: s}
				base, events, children, groups = s, s, o.ChildStore(), o
				attach = func(g Group, j []queue.Job, c *queue.Transition) { c.Spawn = g.Spawn(j) }
			} else {
				db := scenariotest.Open(t, backend, "policy_jobs", "policy_events", "policy_results", "policy_groups", "policy_children")
				s := gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: "policy_jobs", Events: "policy_events", Results: "policy_results"}}
				o, err := NewSQL(s, "policy")
				if err != nil {
					t.Fatal(err)
				}
				if err := o.EnsureTables(context.Background()); err != nil {
					t.Fatal(err)
				}
				base, events, children, groups = s, s, o.ChildStore(), o
				attach = func(g Group, j []queue.Job, c *queue.Transition) { c.Effect = SpawnEffect(o, g, j) }
			}
			for _, tc := range []struct {
				name      string
				policy    JoinPolicy
				quorum    int
				failure   []bool
				want      int
				satisfied bool
			}{
				{"all", WaitAll, 0, []bool{false, true, false}, 3, true},
				{"any", WaitAny, 0, []bool{true, false, false}, 1, true},
				{"first-success", WaitFirstSuccess, 0, []bool{true, false, false}, 2, true},
				{"first-success-impossible", WaitFirstSuccess, 0, []bool{true, true, true}, 3, false},
				{"quorum", WaitQuorum, 2, []bool{false, false, true}, 2, true},
				{"quorum-impossible", WaitQuorum, 3, []bool{true, false, false}, 1, false},
			} {
				t.Run(tc.name, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
					defer cancel()
					must := func(err error) {
						t.Helper()
						if err != nil {
							t.Fatal(err)
						}
					}
					id := "parent-" + tc.name
					kind := "child-" + tc.name
					job := func(id, kind string) queue.Job {
						return queue.Job{ID: id, Kind: kind, Version: "1", Subject: "test", Payload: []byte("0"), ReadyAt: time.Now()}
					}
					must(base.Transact(ctx, func(tx queue.Transaction) error { return base.Enqueue(ctx, tx, job(id, id)) }))
					p, err := base.Claim(ctx, id, "1", 1, time.Minute)
					must(err)
					if len(p) != 1 {
						t.Fatal("missing parent")
					}
					g := NewGroup(id, 0, 0, time.Now().Add(time.Minute))
					g.Policy, g.Quorum = tc.policy, tc.quorum
					jobs := []queue.Job{job(g.ChildID(0), kind), job(g.ChildID(1), kind), job(g.ChildID(2), kind)}
					change := queue.Transition{Wait: g.Wait(), Payload: []byte("0")}
					attach(g, jobs, &change)
					must(base.Apply(ctx, p[0], change))
					empty, err := groups.ReceiptsAfter(ctx, g, 0)
					must(err)
					if empty.Cursor != 0 || empty.Finished || len(empty.Receipts) != 0 {
						t.Fatalf("unexpected initial page: %+v", empty)
					}
					if _, err := groups.ReceiptsAfter(ctx, g, 1); err == nil {
						t.Fatal("accepted future cursor")
					}
					claimed, err := children.Claim(ctx, kind, "1", 3, time.Minute)
					must(err)
					if len(claimed) != 3 {
						t.Fatal("missing children")
					}
					// Complete out of spawn order to detect invalid snapshot indexing.
					byID := map[string]queue.Job{}
					for _, j := range claimed {
						byID[j.ID] = j
					}
					var frozen Decision
					for i, index := range []int{2, 0, 1} {
						j := byID[g.ChildID(index)]
						if tc.failure[i] {
							must(children.Fail(ctx, j, errors.New("failed")))
						} else {
							must(children.Apply(ctx, j, queue.Transition{Complete: true, Result: []byte(fmt.Sprint(index))}))
						}
						page, err := groups.ReceiptsAfter(ctx, g, i)
						must(err)
						if page.Cursor != i+1 || page.Finished != (i == 2) || len(page.Receipts) != 1 || page.Receipts[0].Index != index || page.Receipts[0].Failed != tc.failure[i] {
							t.Fatalf("receipt delta: %+v", page)
						}
						replayed, err := groups.ReceiptsAfter(ctx, g, i)
						must(err)
						if !reflect.DeepEqual(page, replayed) {
							t.Fatalf("receipt page replay changed: %+v vs %+v", page, replayed)
						}
						decision, err := groups.Decision(ctx, g)
						if i+1 < tc.want {
							if !errors.Is(err, ErrPending) {
								t.Fatalf("early decision: %+v %v", decision, err)
							}
							if _, err := events.Event(ctx, id, g.Key(), g.Deadline); !errors.Is(err, queue.ErrEventPending) {
								t.Fatalf("early wake: %v", err)
							}
						} else if i+1 == tc.want {
							must(err)
							if decision.Satisfied != tc.satisfied || len(decision.Receipts) != tc.want {
								t.Fatalf("decision: %+v", decision)
							}
							frozen = decision
							if tc.want < 3 {
								if _, err := groups.Results(ctx, g); !errors.Is(err, ErrPending) {
									t.Fatalf("full results prematurely ready: %v", err)
								}
							}
							p, err = base.Claim(ctx, id, "1", 1, time.Minute)
							must(err)
							if len(p) != 1 {
								t.Fatal("not woken")
							}
							payload, err := events.Event(ctx, id, g.Key(), g.Deadline)
							must(err)
							expected := "join-ready"
							if tc.policy == WaitAll {
								expected = "all-terminal"
							}
							if string(payload) != expected {
								t.Fatal(string(payload))
							}
							must(base.Apply(ctx, p[0], queue.Transition{Complete: true, Result: []byte("done")}))
						} else {
							must(err)
							if !reflect.DeepEqual(decision, frozen) {
								t.Fatalf("decision changed: %+v vs %+v", decision, frozen)
							}
						}
					}
					all, err := groups.ReceiptsAfter(ctx, g, 0)
					must(err)
					if all.Cursor != 3 || !all.Finished || len(all.Receipts) != 3 || all.Receipts[0].Index != 2 || all.Receipts[1].Index != 0 || all.Receipts[2].Index != 1 {
						t.Fatalf("completion order: %+v", all)
					}
					last, err := groups.ReceiptsAfter(ctx, g, 3)
					must(err)
					if last.Cursor != 3 || !last.Finished || len(last.Receipts) != 0 {
						t.Fatalf("terminal cursor: %+v", last)
					}
					wrong := g
					wrong.ParentID = "another-parent"
					if _, err := groups.ReceiptsAfter(ctx, wrong, 0); err == nil {
						t.Fatal("accepted wrong parent")
					}
					rows, err := groups.Results(ctx, g)
					must(err)
					if len(rows) != 3 {
						t.Fatal(rows)
					}
					for i, r := range rows {
						if r.Index != i || r.ID != g.ChildID(i) {
							t.Fatal(r)
						}
					}
				})
			}
			t.Run("cancel-remainder", func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				must := func(err error) {
					t.Helper()
					if err != nil {
						t.Fatal(err)
					}
				}
				id := "cancel-parent"
				kind := "cancel-policy-child"
				job := func(id, kind string) queue.Job {
					return queue.Job{ID: id, Kind: kind, Version: "1", Subject: "test", Payload: []byte("0"), ReadyAt: time.Now()}
				}
				must(base.Transact(ctx, func(tx queue.Transaction) error { return base.Enqueue(ctx, tx, job(id, id)) }))
				p, err := base.Claim(ctx, id, "1", 1, time.Minute)
				must(err)
				if len(p) != 1 {
					t.Fatal("missing parent")
				}
				g := NewGroup(id, 0, 0, time.Now().Add(time.Minute))
				g.Policy = WaitFirstSuccess
				c := queue.Transition{Wait: g.Wait(), Payload: []byte("0")}
				attach(g, []queue.Job{job(g.ChildID(0), kind), job(g.ChildID(1), kind), job(g.ChildID(2), kind)}, &c)
				must(base.Apply(ctx, p[0], c))
				claimed, err := children.Claim(ctx, kind, "1", 1, time.Minute)
				must(err)
				if len(claimed) != 1 {
					t.Fatal("missing child")
				}
				must(children.Apply(ctx, claimed[0], queue.Transition{Complete: true, Result: []byte("winner")}))
				before, err := groups.Decision(ctx, g)
				must(err)
				n, err := (Scope{Group: g}).Cancel(ctx, groups, "winner found")
				must(err)
				if n != 2 {
					t.Fatal(n)
				}
				after, err := groups.Decision(ctx, g)
				must(err)
				if !reflect.DeepEqual(before, after) || !after.Satisfied || len(after.Receipts) != 1 {
					t.Fatalf("changed decision: %+v", after)
				}
				delta, err := groups.ReceiptsAfter(ctx, g, 1)
				must(err)
				if delta.Cursor != 3 || !delta.Finished || len(delta.Receipts) != 2 || !delta.Receipts[0].Cancelled || !delta.Receipts[1].Cancelled {
					t.Fatalf("cancelled receipt delta: %+v", delta)
				}
				rows, err := groups.Results(ctx, g)
				must(err)
				cancelled := 0
				for _, r := range rows {
					if r.Cancelled {
						cancelled++
					}
				}
				if len(rows) != 3 || cancelled != 2 {
					t.Fatal(rows)
				}
			})
		})
	}
}
