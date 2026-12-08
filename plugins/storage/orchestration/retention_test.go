package orchestration

import (
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	. "github.com/liangyt123/stepharbor/src/orchestration"
)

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

func TestReleaseTerminalGroup(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			var base, child queue.Store
			var reader queue.ResultReader
			var groups interface {
				ScopeStore
				DecisionReader
				RetentionStore
			}
			var attach func(Group, []queue.Job, *queue.Transition)
			var inspect func(Group)
			var purge func()
			if backend == "redis" {
				addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
				if addr == "" {
					t.Skip("requires Redis")
				}
				client := redis.NewClient(&redis.Options{Addr: addr})
				defer client.Close()
				b := redisqueue.Store{Client: client, Prefix: fmt.Sprintf("release-%d", time.Now().UnixNano())}
				s := Redis{Base: b}
				base, child, reader, groups = b, s.ChildStore(), b, s
				attach = func(g Group, j []queue.Job, c *queue.Transition) { c.Spawn = g.Spawn(j) }
				inspect = func(g Group) {
					if _, err := s.Results(ctx, g); !errors.Is(err, redisqueue.ErrJobMissing) {
						t.Fatal(err)
					}
				}
				purge = func() {
					n, err := b.PurgeCompleted(ctx, time.Now().Add(time.Second), 1000)
					must(err)
					if n < 1 {
						t.Fatal("nothing purged")
					}
				}
			} else {
				db := scenariotest.Open(t, backend, "release_jobs", "release_events", "release_results", "release_groups", "release_children")
				b := gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: "release_jobs", Events: "release_events", Results: "release_results"}}
				s, err := NewSQL(b, "release")
				must(err)
				must(s.EnsureTables(ctx))
				base, child, reader, groups = b, s.ChildStore(), b, s
				attach = func(g Group, j []queue.Job, c *queue.Transition) { c.Effect = SpawnEffect(s, g, j) }
				inspect = func(g Group) {
					var count int64
					must(db.Table("release_children").Where("group_id = ?", g.ID).Count(&count).Error)
					if count != 0 {
						t.Fatal(count)
					}
					must(db.Table("release_groups").Where("id = ?", g.ID).Count(&count).Error)
					if count != 0 {
						t.Fatal(count)
					}
				}
			}
			job := func(id, kind string) queue.Job {
				return queue.Job{ID: id, Kind: kind, Version: "1", Subject: "test", Payload: []byte("0"), ReadyAt: time.Now()}
			}
			for _, mode := range []string{"complete", "failed", "early", "purged"} {
				if mode == "purged" && purge == nil {
					continue
				}
				t.Run(mode, func(t *testing.T) {
					id := "parent-" + mode
					must(base.Transact(ctx, func(tx queue.Transaction) error { return base.Enqueue(ctx, tx, job(id, id)) }))
					p, err := base.Claim(ctx, id, "1", 1, time.Minute)
					must(err)
					if len(p) != 1 {
						t.Fatal(len(p))
					}
					g := NewGroup(id, 0, 0, time.Now().Add(time.Minute))
					g.Policy = WaitFirstSuccess
					n := scenariotest.Size(4, 1000)
					if mode != "complete" {
						n = 4
					}
					jobs := make([]queue.Job, n)
					for i := range jobs {
						jobs[i] = job(g.ChildID(i), "child-"+mode)
					}
					c := queue.Transition{Wait: g.Wait(), Payload: []byte("0")}
					attach(g, jobs, &c)
					must(base.Apply(ctx, p[0], c))
					if ok, err := groups.ReleaseGroup(ctx, g); ok || !errors.Is(err, ErrGroupBusy) {
						t.Fatal(ok, err)
					}
					cs, err := child.Claim(ctx, "child-"+mode, "1", n, time.Minute)
					must(err)
					if len(cs) != n {
						t.Fatal(len(cs))
					}
					must(child.Apply(ctx, cs[0], queue.Transition{Complete: true, Result: []byte("7")}))
					if mode == "early" {
						p, err = base.Claim(ctx, id, "1", 1, time.Minute)
						must(err)
						if len(p) != 1 {
							t.Fatal("not woken")
						}
						must(base.Apply(ctx, p[0], queue.Transition{Complete: true, Result: []byte("1")}))
						if ok, err := groups.ReleaseGroup(ctx, g); ok || !errors.Is(err, ErrGroupBusy) {
							t.Fatal(ok, err)
						}
					}
					// The remaining children are terminal, including failed or cancelled ones.
					must(child.Fail(ctx, cs[1], errors.New("experiment failed")))
					_, err = groups.Cancel(ctx, g, "stop")
					must(err)
					if mode != "early" {
						if ok, err := groups.ReleaseGroup(ctx, g); ok || !errors.Is(err, ErrGroupBusy) {
							t.Fatal(ok, err)
						}
						p, err = base.Claim(ctx, id, "1", 1, time.Minute)
						must(err)
						if len(p) != 1 {
							t.Fatal("not woken")
						}
						if mode == "failed" {
							must(base.Fail(ctx, p[0], errors.New("parent failed")))
						} else {
							must(base.Apply(ctx, p[0], queue.Transition{Complete: true, Result: []byte("1")}))
						}
					}
					if mode == "failed" {
						if ok, err := groups.ReleaseGroup(ctx, g); ok || !errors.Is(err, ErrGroupBusy) {
							t.Fatal(ok, err)
						}
						return
					}
					wrong := g
					wrong.ParentID = "wrong"
					if ok, err := groups.ReleaseGroup(ctx, wrong); ok || err == nil {
						t.Fatal(ok, err)
					}
					var before int
					must(reader.LoadResult(ctx, cs[0].ID, &before, recordcodec.UnmarshalRecord))
					if before != 7 {
						t.Fatal(before)
					}
					if mode == "purged" {
						purge()
					}
					start := time.Now()
					ok, err := groups.ReleaseGroup(ctx, g)
					must(err)
					if !ok {
						t.Fatal("not released")
					}
					elapsed := time.Since(start)
					ok, err = groups.ReleaseGroup(ctx, g)
					must(err)
					if ok {
						t.Fatal("not idempotent")
					}
					inspect(g)
					var after int
					err = reader.LoadResult(ctx, cs[0].ID, &after, recordcodec.UnmarshalRecord)
					if mode == "purged" {
						if !errors.Is(err, queue.ErrResultPending) {
							t.Fatal(err)
						}
					} else {
						must(err)
						if after != 7 {
							t.Fatal(after)
						}
					}
					if mode == "complete" {
						t.Logf("SCENARIO_REPORT scenario=release-group backend=%s children=%d release_ms=%.3f", backend, n, float64(elapsed.Microseconds())/1000)
					}
				})
			}
		})
	}
}
