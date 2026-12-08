package main

import (
	"context"
	"errors"
	"fmt"
	storagejoin "github.com/liangyt123/stepharbor/plugins/storage/orchestration"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/examples/internal/exampletest"
	"github.com/liangyt123/stepharbor/internal/scenariotest"
	"github.com/liangyt123/stepharbor/plugins/artifact"
	redisbudget "github.com/liangyt123/stepharbor/plugins/budget/redis"
	sqlbudget "github.com/liangyt123/stepharbor/plugins/budget/sql"
	"github.com/liangyt123/stepharbor/plugins/executor"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	redisqueue "github.com/liangyt123/stepharbor/plugins/storage/redis"
	"github.com/liangyt123/stepharbor/src/budget"
	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/search"
	"github.com/liangyt123/stepharbor/src/workflow"

	"github.com/redis/go-redis/v9"
)

func runResearch(t *testing.T, ctx context.Context, backend string, base exampletest.Store, join orchestration.SpawnBackend, childStore queue.Store, ledger budget.Store, exec executor.Executor, blobs artifact.Store, execCount func() int64) {
	t.Helper()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	const id = "research"
	const count = 10 // five coarse, two refine, two fine, one reproduction
	must(ledger.Create(ctx, id, budget.Units{Experiments: count}))
	build := func() (*workflow.Plan[search.State[investigation, hypothesis], search.State[investigation, hypothesis]], *workflow.Plan[hypothesis, evidence]) {
		t.Helper()
		child, err := researchChild(ledger, exec, blobs)
		must(err)
		parent, err := search.Build("multiround", "1", search.Limits{MaxRounds: 4, MaxPerRound: 5, MaxCandidates: count, RoundTimeout: time.Minute}, researchStrategy(), child, join)
		must(err)
		return parent, child
	}
	parent, child := build()
	state := search.State[investigation, hypothesis]{Data: investigation{Ledger: id, Deadline: time.Now().UTC().Add(2 * time.Minute)}}
	must(base.Transact(ctx, func(tx queue.Transaction) error {
		return parent.Enqueue(ctx, base, tx, id, "science", state, time.Now())
	}))
	jobs, err := base.Claim(ctx, "multiround.*", "1", 1, time.Minute)
	must(err)
	if len(jobs) != 1 {
		t.Fatal(jobs)
	}
	handler, err := parent.Handler(base)
	must(err)
	change, err := handler(ctx, jobs[0])
	must(err)
	start := time.Now()
	must(base.Apply(ctx, jobs[0], change))
	if err := base.Apply(ctx, jobs[0], change); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatal("duplicate spawn", err)
	}
	// Simulate crash after remote execution and budget settlement but before
	// the child completion commit: run the same leased handler again.
	jobs, err = childStore.Claim(ctx, "research-evaluation.*", "1", 1, time.Minute)
	must(err)
	if len(jobs) != 1 {
		t.Fatal(jobs)
	}
	ch, err := child.Handler(base)
	must(err)
	first, err := ch(ctx, jobs[0])
	must(err)
	parent, child = build() // recreate typed plans, no in-memory progress required
	ch, err = child.Handler(base)
	must(err)
	replay, err := ch(ctx, jobs[0])
	must(err)
	if string(first.Result) != string(replay.Result) {
		t.Fatal("replayed result changed")
	}
	must(childStore.Apply(ctx, jobs[0], replay))
	pw, err := parent.NewWorker(base, base, exampletest.Config(t, 2))
	must(err)
	cw, err := child.NewWorker(childStore, base, exampletest.Config(t, 12))
	must(err)
	stop := exampletest.Start(t, ctx, pw, cw)
	defer stop()
	result := exampletest.Await(t, ctx, base, parent, id)
	if result.Status != search.Converged || result.Round != 4 || result.Issued != count || result.Data.Best.Candidate != 7 || result.Data.Best.Score != 0 || !result.Data.Verified || result.Data.Failed != 0 || len(result.Data.History) != count {
		t.Fatalf("unexpected investigation: %+v", result)
	}
	snap, err := ledger.Snapshot(ctx, id)
	must(err)
	if snap.Held != (budget.Units{}) || snap.Spent.Experiments != count || execCount() != count {
		t.Fatalf("execution/budget mismatch: %+v count=%d", snap, execCount())
	}
	if _, err := ledger.Reserve(ctx, id, "extra", budget.Units{Experiments: 1}); !errors.Is(err, budget.ErrExhausted) {
		t.Fatal("budget overrun", err)
	}
	// Every evidence reference survives independently of the workflow state.
	for _, ref := range result.Data.History {
		r, err := blobs.Open(ctx, ref)
		must(err)
		r.Close()
	}
	t.Logf("SCENARIO_REPORT scenario=scientific-multiround backend=%s rounds=%d experiments=%d replayed=1 verified=%t elapsed=%s", backend, result.Round, result.Issued, result.Data.Verified, time.Since(start))
}

func TestScientificMultiroundScenario(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			// The trusted local execution fixture has its own independent ledger.
			edb := scenariotest.Open(t, "sqlite")
			if err := edb.AutoMigrate(&executionRow{}); err != nil {
				t.Fatal(err)
			}
			blobs, err := artifact.NewFilesystem(t.TempDir(), 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(executionService(edb, blobs))
			defer srv.Close()
			exec, err := executor.NewHTTP(srv.URL, "", 10*time.Second, 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			count := func() int64 {
				var n int64
				if err := edb.Model(&executionRow{}).Count(&n).Error; err != nil {
					t.Fatal(err)
				}
				return n
			}
			if backend == "redis" {
				addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
				if addr == "" {
					t.Skip("requires Redis")
				}
				client := redis.NewClient(&redis.Options{Addr: addr})
				defer client.Close()
				prefix := fmt.Sprintf("multiround_%d", time.Now().UnixNano())
				base := redisqueue.Store{Client: client, Prefix: prefix}
				join := redisqueue.JoinStore{Base: base}
				ledger, err := redisbudget.NewRedis(client, prefix)
				if err != nil {
					t.Fatal(err)
				}
				runResearch(t, ctx, backend, base, join, join.ChildStore(), ledger, exec, blobs, count)
				return
			}
			db := scenariotest.Open(t, backend, "multiround_jobs", "multiround_events", "multiround_results", "multiround_groups", "multiround_children", "multiround_budget_ledgers", "multiround_budget_reservations")
			base := gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: "multiround_jobs", Events: "multiround_events", Results: "multiround_results"}, Wakeup: &queue.Wakeup{}}
			join, err := storagejoin.NewSQL(base, "multiround")
			if err != nil {
				t.Fatal(err)
			}
			if err := join.EnsureTables(ctx); err != nil {
				t.Fatal(err)
			}
			ledger, err := sqlbudget.NewSQL(db, "multiround")
			if err != nil {
				t.Fatal(err)
			}
			if err := ledger.EnsureTables(ctx); err != nil {
				t.Fatal(err)
			}
			runResearch(t, ctx, backend, base, join, join.ChildStore(), ledger, exec, blobs, count)
		})
	}
}
