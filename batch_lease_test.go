package stepharbor_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/internal/scenariotest"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	memoryqueue "github.com/liangyt123/stepharbor/plugins/storage/memory"
	"github.com/liangyt123/stepharbor/plugins/storage/preset"
	redisqueue "github.com/liangyt123/stepharbor/plugins/storage/redis"
	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/recovery"
	"github.com/liangyt123/stepharbor/src/scheduler"
	"github.com/liangyt123/stepharbor/src/search"
	"github.com/liangyt123/stepharbor/src/worker"
	"github.com/liangyt123/stepharbor/src/workflow"
)

func leaseTestStorage(t *testing.T, backend, prefix string) (stepharbor.Config, *gorm.DB, redisqueue.Store) {
	t.Helper()
	if backend == "postgres" {
		db := scenariotest.Open(t, backend, prefix+"_jobs", prefix+"_events", prefix+"_results", prefix+"_groups", prefix+"_children",
			prefix+"_cancellations", prefix+"_dag_runs", prefix+"_dag_nodes", prefix+"_dag_edges")
		return preset.SQL(gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: prefix + "_jobs"}}, prefix), db, redisqueue.Store{}
	}
	addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
	if addr == "" {
		t.Skip("requires Redis")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	store := redisqueue.Store{Client: client, Prefix: fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())}
	t.Cleanup(func() {
		defer client.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		root := "stepharbor:store:v3:" + base64.RawURLEncoding.EncodeToString([]byte(store.Prefix))
		it := client.Scan(ctx, 0, root+":*", 100).Iterator()
		var keys []string
		for it.Next(ctx) {
			keys = append(keys, it.Val())
		}
		must(t, it.Err())
		if len(keys) > 0 {
			must(t, client.Unlink(ctx, keys...).Err())
		}
	})
	return preset.Redis(store), nil, store
}

func testBatchLeaseBackends(t *testing.T, run func(*testing.T, string)) {
	t.Helper()
	for _, backend := range []string{"postgres", "redis"} {
		t.Run(backend, func(t *testing.T) { run(t, backend) })
	}
}

func memoryLeaseTestStorage(t *testing.T) (stepharbor.Config, *memoryqueue.Store) {
	t.Helper()
	// Reopen the application over the same process-local transaction domain.
	store, err := memoryqueue.New()
	must(t, err)
	join := store.Joins()
	cfg := preset.New(stepharbor.CustomStorage(func(context.Context) (stepharbor.StorageAdapter, error) {
		return stepharbor.StorageAdapter{Base: store, Child: join.ChildStore(), Join: join, Tree: join, Graph: store.Graphs()}, nil
	}))
	return cfg, store
}

func joinLeaseTestStorage(t *testing.T, backend, prefix string) (stepharbor.Config, *gorm.DB, redisqueue.Store, *memoryqueue.Store) {
	t.Helper()
	if backend == "memory" {
		cfg, store := memoryLeaseTestStorage(t)
		return cfg, nil, redisqueue.Store{}, store
	}
	cfg, db, store := leaseTestStorage(t, backend, prefix)
	return cfg, db, store, nil
}

func memoryWaitGroup(t *testing.T, ctx context.Context, store *memoryqueue.Store, parent string) orchestration.Group {
	t.Helper()
	status, err := store.InspectJob(ctx, parent)
	must(t, err)
	id, ok := strings.CutPrefix(status.WaitKey, "join:")
	if !ok || !orchestration.ValidGroupID(id) {
		t.Fatalf("parent has no join wait: %+v", status)
	}
	return orchestration.Group{ParentID: parent, ID: id}
}

func TestFanOutBatchLeaseRestart(t *testing.T) {
	t.Run("memory", func(t *testing.T) { testFanOutBatchLeaseRestart(t, "memory") })
	testBatchLeaseBackends(t, testFanOutBatchLeaseRestart)
}

func testFanOutBatchLeaseRestart(t *testing.T, backend string) {
	const prefix = "fanout_lease"
	base, db, redisStore, memoryStore := joinLeaseTestStorage(t, backend, prefix)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	type state struct{ Items, Results []int }
	var fastCalls, slowCalls atomic.Int32
	slowStarted := make(chan struct{}, 1)
	resume := make(chan struct{})
	cancelStarted := make(chan struct{}, 1)
	child, err := workflow.Flow(recordcodec.RecordOptions{}, "leased-fanout-child", "1", func(n int) int { return n },
		workflow.Compute("evaluate", func(ctx context.Context, n int) (int, error) {
			if n < 0 {
				return 0, recovery.Permanent(errors.New("bad child"))
			}
			if n == 3 {
				cancelStarted <- struct{}{}
				<-ctx.Done()
				return 0, ctx.Err()
			}
			if n == 2 {
				if slowCalls.Add(1) == 1 {
					slowStarted <- struct{}{}
				}
				select {
				case <-resume:
				case <-ctx.Done():
					return 0, ctx.Err()
				}
			} else {
				fastCalls.Add(1)
			}
			return n * 10, nil
		}))
	must(t, err)
	open := func() (*stepharbor.App, *stepharbor.Handle[state, stepharbor.FanOutResult[state]]) {
		t.Helper()
		cfg := base
		// The deliberately blocked child keeps a CPU slot. Its sibling must
		// be able to complete independently of the order goroutines start.
		cfg.Resources = scheduler.ResourceConfig{CPUSlots: 2, DatabaseSlots: 2, LiveSlots: 4}
		cfg.ConfigureWorker = func(_ stepharbor.WorkerInfo, w *worker.Config) error {
			w.Lease = 450 * time.Millisecond
			return nil
		}
		app, err := stepharbor.Open(ctx, cfg)
		must(t, err)
		h, err := stepharbor.FanOut(app, "leased-fanout", "1", 2, time.Minute,
			func(_ context.Context, s state) ([]int, error) { return s.Items, nil }, child,
			func(_ context.Context, s state, results []int) (state, error) {
				s.Results = results
				return s, nil
			})
		must(t, err)
		must(t, app.Start(ctx))
		return app, h
	}
	first, h := open()
	defer first.Abort()
	must(t, h.Submit(ctx, "restart", state{Items: []int{1, 2}}))
	select {
	case <-slowStarted:
	case <-ctx.Done():
		t.Fatal("slow child did not start")
	}
	var memoryGroup orchestration.Group
	if memoryStore != nil {
		memoryGroup = memoryWaitGroup(t, ctx, memoryStore, h.JobID("restart"))
		_, err := memoryStore.InspectJob(ctx, "join-run:"+memoryGroup.ID)
		must(t, err)
	}
	for {
		var acknowledged bool
		if db != nil {
			var count int64
			must(t, db.Table(prefix+"_children").Where("terminal = ? AND position = ?", true, 0).Count(&count).Error)
			acknowledged = count == 1
		} else if memoryStore != nil {
			page, err := memoryStore.Joins().ReceiptsAfter(ctx, memoryGroup, 0)
			must(t, err)
			acknowledged = len(page.Receipts) == 1 && page.Receipts[0].Index == 0
		} else {
			parent := h.JobID("restart")
			groups, err := redisStore.TreeGroups(ctx, parent, "", 2)
			must(t, err)
			if len(groups) == 1 {
				_, _, receipts, err := redisStore.JoinReceiptsAfter(ctx, parent, groups[0].ID, 0)
				must(t, err)
				acknowledged = len(receipts) == 1 && receipts[0].Index == 0
			}
		}
		if acknowledged {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("completed child was not checkpointed")
		case <-time.After(5 * time.Millisecond):
		}
	}
	must(t, first.Abort())
	close(resume)
	second, h := open()
	defer second.Abort()
	result, err := h.Await(ctx, "restart")
	must(t, err)
	if !result.Completed || result.Issued != 2 || !slices.Equal(result.Data.Results, []int{10, 20}) || fastCalls.Load() != 1 || slowCalls.Load() != 2 {
		t.Fatalf("recovery lost a checkpoint or result order: %+v, calls %d/%d", result, fastCalls.Load(), slowCalls.Load())
	}
	if db != nil {
		var jobs int64
		must(t, db.Table(prefix+"_jobs").Count(&jobs).Error)
		if jobs != 2 {
			t.Fatalf("expected a parent and batch job, got %d queue jobs", jobs)
		}
	}
	if result, err := h.Run(ctx, "failed-child", state{Items: []int{1, -1}}); err == nil || result.Completed {
		t.Fatalf("fan-out accepted failed child: result=%+v err=%v", result, err)
	}
	must(t, h.Submit(ctx, "stop", state{Items: []int{3}}))
	select {
	case <-cancelStarted:
	case <-ctx.Done():
		t.Fatal("child did not start before cancellation")
	}
	if memoryStore != nil {
		memoryGroup = memoryWaitGroup(t, ctx, memoryStore, h.JobID("stop"))
		_, err := memoryStore.InspectJob(ctx, "join-run:"+memoryGroup.ID)
		if !errors.Is(err, queue.ErrJobNotFound) {
			t.Fatalf("single child used a batch lease: %v", err)
		}
	}
	must(t, h.Cancel(ctx, "stop", "stop batch"))
	must(t, h.Cancel(ctx, "stop", "stop batch"))
	status, err := h.Status(ctx, "stop")
	must(t, err)
	if status.State != queue.JobCancelled {
		t.Fatal(status)
	}
	if db != nil {
		var cancelled int64
		must(t, db.Table(prefix+"_children").Where("cancelled = ? AND error = ?", true, "stop batch").Count(&cancelled).Error)
		if cancelled != 1 {
			t.Fatalf("cancelled %d leased children", cancelled)
		}
	} else if memoryStore != nil {
		rows, err := memoryStore.Joins().Results(ctx, memoryGroup)
		must(t, err)
		if len(rows) != 1 || !rows[0].Cancelled || rows[0].Error != "stop batch" {
			t.Fatal(rows)
		}
	} else {
		parent := h.JobID("stop")
		groups, err := redisStore.TreeGroups(ctx, parent, "", 2)
		must(t, err)
		if len(groups) != 1 {
			t.Fatal(groups)
		}
		rows, err := redisStore.JoinReceipts(ctx, parent, groups[0].ID)
		must(t, err)
		if len(rows) != 1 || !rows[0].Cancelled || rows[0].Error != "stop batch" {
			t.Fatal(rows)
		}
	}
}

func TestSearchUsesBatchLeaseAcrossRounds(t *testing.T) {
	t.Run("memory", func(t *testing.T) { testSearchUsesBatchLeaseAcrossRounds(t, "memory") })
	testBatchLeaseBackends(t, testSearchUsesBatchLeaseAcrossRounds)
}

func testSearchUsesBatchLeaseAcrossRounds(t *testing.T, backend string) {
	const prefix = "search_lease"
	const retryBurst = 64
	cfg, db, redisStore, memoryStore := joinLeaseTestStorage(t, backend, prefix)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cfg.ConfigureWorker = func(_ stepharbor.WorkerInfo, w *worker.Config) error {
		w.Recovery.BaseDelay = 5 * time.Millisecond
		return nil
	}
	app, err := stepharbor.Open(ctx, cfg)
	must(t, err)
	defer app.Abort()
	child, err := workflow.Build(workflow.Spec[int, int]{Codec: recordcodec.RecordOptions{}, Name: "leased-search-child", Version: "1", Start: "score", Result: func(n int) int { return 2 * n },
		Steps: map[string]workflow.Step[int]{"score": {ReplaySafe: true,
			Run: func(_ context.Context, info workflow.StepContext, n int) (workflow.Outcome[int], error) {
				if n < 0 {
					return workflow.Outcome[int]{}, recovery.Permanent(errors.New("bad candidate"))
				}
				if n >= 10 && info.Attempt == 1 {
					return workflow.Outcome[int]{}, errors.New("retry this candidate")
				}
				return workflow.Complete(n), nil
			},
		}},
	})
	must(t, err)
	type state struct{ Round, Sum, Failed int }
	items := [][]int{{1, 2}, {-1}, {4, 5}}
	wantSum := 2 * (1 + 2 + 4 + 5)
	for i := range retryBurst {
		candidate := i + 10
		items[1] = append(items[1], candidate)
		wantSum += 2 * candidate
	}
	strategy := search.Strategy[state, int, int]{
		Generate: func(_ context.Context, s state, _ int) ([]int, error) { return items[s.Round], nil },
		Update: func(_ context.Context, s state, rows []search.Evaluation[int, int]) (state, error) {
			for i, row := range rows {
				if row.Index != i || row.Candidate != items[s.Round][i] || row.Cancelled {
					return s, errors.New("round order changed")
				}
				if row.Failed {
					s.Failed++
				} else {
					s.Sum += row.Value
				}
			}
			s.Round++
			return s, nil
		},
		Stop: func(state) bool { return false },
	}
	h, err := stepharbor.BindSearch(app, "leased-search", "1", search.Limits{
		MaxRounds: 3, MaxPerRound: retryBurst + 1, MaxCandidates: retryBurst + 5, RoundTimeout: time.Minute,
	}, strategy, child)
	must(t, err)
	must(t, app.Start(ctx))
	result, err := h.Run(ctx, "search", state{})
	must(t, err)
	if result.Status != search.RoundLimit || result.Issued != retryBurst+5 || result.Data != (state{Round: 3, Sum: wantSum, Failed: 1}) {
		t.Fatal(result)
	}
	if memoryStore != nil {
		return
	}
	if db == nil {
		groups, err := redisStore.TreeGroups(ctx, h.JobID("search"), "", 4)
		must(t, err)
		if len(groups) != 3 {
			t.Fatalf("expected three groups, got %v", groups)
		}
		for _, group := range groups {
			_, err := redisStore.InspectJob(ctx, "join-run:"+group.ID)
			must(t, err)
		}
		return
	}
	var batches int64
	must(t, db.Table(prefix+"_groups").Where("leased = ? AND finished = expected", true).Count(&batches).Error)
	if batches != 3 {
		t.Fatalf("expected three leased rounds, got %d", batches)
	}
	var retried int64
	must(t, db.Table(prefix+"_children").Where("attempts = ? AND terminal = ? AND failed = ?", 2, true, false).Count(&retried).Error)
	if retried != retryBurst {
		t.Fatalf("expected %d persisted successful retries, got %d", retryBurst, retried)
	}
}
