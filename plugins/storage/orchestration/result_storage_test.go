package orchestration

import . "github.com/liangyt123/stepharbor/src/orchestration"

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	codec "github.com/liangyt123/stepharbor/plugins/codec/record"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	redisqueue "github.com/liangyt123/stepharbor/plugins/storage/redis"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/redis/go-redis/v9"
)

func TestCanonicalChildResult(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			must := func(e error) {
				t.Helper()
				if e != nil {
					t.Fatal(e)
				}
			}
			var base, child queue.Store
			var reader queue.ResultReader
			var groups interface {
				ScopeStore
				DecisionReader
			}
			var attach func(Group, []queue.Job, *queue.Transition)
			var inspect func(string, int)
			var after func(Group, string)
			if backend == "redis" {
				addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
				if addr == "" {
					t.Skip("requires Redis")
				}
				client := redis.NewClient(&redis.Options{Addr: addr})
				defer client.Close()
				prefix := fmt.Sprintf("canonical-%d", time.Now().UnixNano())
				b := redisqueue.Store{Client: client, Prefix: prefix}
				s := Redis{Base: b}
				base, child, reader, groups = b, s.ChildStore(), b, s
				attach = func(g Group, j []queue.Job, c *queue.Transition) { c.Spawn = g.Spawn(j) }
				inspect = func(id string, _ int) {
					root := "stepharbor:store:v3:" + base64.RawURLEncoding.EncodeToString([]byte(prefix))
					exists, err := client.HExists(ctx, root+":results", id).Result()
					must(err)
					if exists {
						t.Fatal("duplicate Redis result")
					}
				}
				after = func(g Group, id string) {
					n, err := b.PurgeCompleted(ctx, time.Now().Add(time.Second), 100)
					must(err)
					if n != 2 {
						t.Fatal(n)
					}
					var v []byte
					if err := b.LoadResult(ctx, id, &v, codec.UnmarshalRecord); !errors.Is(err, queue.ErrResultPending) {
						t.Fatal(err)
					}
					rows, err := s.Results(ctx, g)
					must(err)
					if len(rows) != 3 {
						t.Fatal(rows)
					}
					d, err := s.Decision(ctx, g)
					must(err)
					if !d.Satisfied || len(d.Receipts) != 1 || len(d.Receipts[0].Payload) == 0 {
						t.Fatal(d)
					}
				}
			} else {
				db := scenariotest.Open(t, backend, "canonical_jobs", "canonical_events", "canonical_results", "canonical_groups", "canonical_children")
				b := gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: "canonical_jobs", Events: "canonical_events", Results: "canonical_results"}}
				s, err := NewSQL(b, "canonical")
				must(err)
				must(s.EnsureTables(ctx))
				base, child, reader, groups = b, s.ChildStore(), b, s
				attach = func(g Group, j []queue.Job, c *queue.Transition) { c.Effect = SpawnEffect(s, g, j) }
				inspect = func(id string, size int) {
					var row childRow
					must(db.Table("canonical_children").Where("id = ?", id).Take(&row).Error)
					if len(row.Payload) != 0 || row.ResultSize != size {
						t.Fatal("duplicate or inconsistent receipt")
					}
					var count int64
					must(db.Table("canonical_results").Where("job_id = ?", id).Count(&count).Error)
					if size > 0 && count != 1 || size == 0 && count != 0 {
						t.Fatal(count)
					}
				}
				after = func(g Group, id string) {
					must(db.Exec("DELETE FROM canonical_results WHERE job_id = ?", id).Error)
					if _, err := s.Results(ctx, g); err == nil {
						t.Fatal("missing canonical data silently accepted")
					}
					if _, err := s.Decision(ctx, g); err == nil {
						t.Fatal("missing decision data silently accepted")
					}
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
			g.Policy = WaitFirstSuccess
			change := queue.Transition{Wait: g.Wait(), Payload: []byte("0")}
			attach(g, []queue.Job{job(g.ChildID(0), "child"), job(g.ChildID(1), "child"), job(g.ChildID(2), "child")}, &change)
			must(base.Apply(ctx, p[0], change))
			cs, err := child.Claim(ctx, "child", "1", 3, time.Minute)
			must(err)
			if len(cs) != 3 {
				t.Fatal(len(cs))
			}
			byID := map[string]queue.Job{}
			for _, j := range cs {
				byID[j.ID] = j
			}
			data := bytes.Repeat([]byte{0, 255, 128, 7}, 16384)
			raw, err := (codec.RecordOptions{Compression: codec.None}).Marshal(data)
			must(err)
			items := []queue.ApplyItem{{Job: byID[g.ChildID(2)], Transition: queue.Transition{Complete: true, Result: raw}}, {Job: byID[g.ChildID(0)], Transition: queue.Transition{Complete: true}}}
			if b, ok := child.(queue.BatchApplier); ok {
				for _, err := range b.ApplyBatch(ctx, items) {
					must(err)
				}
			} else {
				for _, it := range items {
					must(child.Apply(ctx, it.Job, it.Transition))
				}
			}
			must(child.Fail(ctx, byID[g.ChildID(1)], errors.New("failed")))
			inspect(g.ChildID(2), len(raw))
			inspect(g.ChildID(0), 0)
			var v []byte
			must(reader.LoadResult(ctx, g.ChildID(2), &v, codec.UnmarshalRecord))
			if !bytes.Equal(v, data) {
				t.Fatal("load result changed")
			}
			rows, err := groups.Results(ctx, g)
			must(err)
			if len(rows) != 3 || len(rows[0].Payload) != 0 || !rows[1].Failed || !bytes.Equal(rows[2].Payload, raw) {
				t.Fatal("invalid joined results")
			}
			d, err := groups.Decision(ctx, g)
			must(err)
			if !d.Satisfied || len(d.Receipts) != 1 || d.Receipts[0].Index != 2 || !bytes.Equal(d.Receipts[0].Payload, raw) {
				t.Fatal("invalid decision")
			}
			after(g, g.ChildID(2))
		})
	}
}
