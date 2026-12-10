package stepharbor_test

import preset "github.com/liangyt123/stepharbor/plugins/storage/preset"

import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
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
	redisqueue "github.com/liangyt123/stepharbor/plugins/storage/redis"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/recovery"
	"github.com/liangyt123/stepharbor/src/scheduler"
	"github.com/liangyt123/stepharbor/src/worker"
	"github.com/liangyt123/stepharbor/src/workflow"
)

func TestDAGBindingAllBackends(t *testing.T) {
	for _, backend := range []string{"memory", "sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			var storage stepharbor.Storage
			switch backend {
			case "memory":
				storage = appstorage.Memory()
			case "sqlite":
				storage = appstorage.SQLite(filepath.Join(t.TempDir(), "dag.db"))
			case "redis":
				addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
				if addr == "" {
					t.Skip("requires Redis")
				}
				client := redis.NewClient(&redis.Options{Addr: addr})
				defer client.Close()
				storage = appstorage.Redis(redisqueue.Store{Client: client, Prefix: fmt.Sprintf("dag-binding-%d", time.Now().UnixNano())})
			default:
				db := scenariotest.Open(t, backend, "graph_bind_jobs", "graph_bind_events", "graph_bind_results", "graph_bind_groups", "graph_bind_children", "graph_bind_cancellations", "graph_bind_dag_runs", "graph_bind_dag_nodes", "graph_bind_dag_edges")
				storage = appstorage.SQL(gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: "graph_bind_jobs", Events: "graph_bind_events", Results: "graph_bind_results"}}, "graph_bind")
			}
			type task = dag.Task[int, int]
			slow := make(chan struct{})
			unblockSlow := sync.OnceFunc(func() { close(slow) })
			fast := make(chan struct{}, 1)
			child, err := workflow.Flow(recordcodec.RecordOptions{}, "original-node", "1", func(s task) int { return s.Input },
				workflow.Transform("sum", func(ctx context.Context, s task) (task, error) {
					if s.ID == "b" && s.GraphID == "graph" {
						select {
						case <-slow:
						case <-ctx.Done():
							return s, ctx.Err()
						}
					}
					if s.ID == "c" && s.GraphID == "graph" {
						select {
						case fast <- struct{}{}:
						default:
						}
					}
					if s.Input < 0 {
						return s, recovery.Permanent(errors.New("negative input"))
					}
					for _, parent := range s.Parents {
						s.Input += parent.Value
					}
					return s, nil
				}))
			must(t, err)
			bind := func(app *stepharbor.App) (*stepharbor.GraphHandle[int, int], error) {
				return stepharbor.BindDAG(app, "dag-diamond", "1", dag.Limits{MaxNodes: 5, MaxParallel: 2}, child)
			}
			open := func() (*stepharbor.App, *stepharbor.GraphHandle[int, int]) {
				t.Helper()
				app, err := stepharbor.Open(ctx, stepharbor.Config{
					Storage:     storage,
					Workers:     2,
					Resources:   scheduler.ResourceConfig{CPUSlots: 2},
					RecordCodec: recordcodec.RecordOptions{},
				})
				must(t, err)
				h, err := bind(app)
				if err != nil {
					_ = app.Close()
					t.Fatal(err)
				}
				must(t, app.Start(ctx))
				return app, h
			}
			app, h := open()
			defer app.Close()
			defer unblockSlow()
			if backend == "redis" {
				called := false
				err := h.Submit(ctx, "unsupported", []dag.Node[int]{{ID: "a"}}, gormqueue.Write(func(*gorm.DB) error {
					called = true
					return nil
				}))
				if err == nil || called {
					t.Fatal("Redis invoked unsupported SQL callback")
				}
			}
			must(t, h.Create(ctx, "graph", []dag.Node[int]{
				{ID: "a", Input: 1},
				{ID: "b", Input: 2},
				{ID: "c", Input: 3, DependsOn: []string{"a"}},
			}))
			select {
			case <-fast:
			case <-ctx.Done():
				t.Fatal("C waited for unrelated B")
			}
			partial, err := h.PartialResult(ctx, "graph")
			must(t, err)
			if _, readBlocked := partial.Values["b"]; partial.Done() || partial.Values["a"] != 1 || readBlocked {
				t.Fatalf("unexpected partial results: %+v", partial)
			}
			must(t, h.Append(ctx, "graph", []dag.Node[int]{{ID: "d", Input: 4, DependsOn: []string{"c", "b"}}}))
			must(t, h.Seal(ctx, "graph"))
			unblockSlow()
			got, err := h.Await(ctx, "graph")
			must(t, err)
			if !got.Done() || len(got.Nodes) != 4 || got.Values["d"] != 10 {
				t.Fatalf("result=%+v", got)
			}
			if err := h.Submit(ctx, "graph", []dag.Node[int]{{ID: "a"}}); err == nil {
				t.Fatal("duplicate graph accepted")
			}
			must(t, app.Close())
			app, h = open()
			defer app.Close()
			if backend == "memory" {
				if _, err := h.Snapshot(ctx, "graph"); !errors.Is(err, dag.ErrGraphAbsent) {
					t.Fatalf("memory graph survived reopen: %v", err)
				}
			} else {
				got, err = h.Await(ctx, "graph")
				must(t, err)
				if !got.Done() || got.Values["d"] != 10 {
					t.Fatalf("restored=%+v", got)
				}
			}

			got, err = h.Run(ctx, "failure", []dag.Node[int]{
				{ID: "a", Input: -1},
				{ID: "b", Input: 2},
				{ID: "c", DependsOn: []string{"a", "b"}},
				{ID: "d", DependsOn: []string{"c"}},
				{ID: "e", Input: 5, DependsOn: []string{"b"}},
			})
			must(t, err)
			if !got.Done() || got.Nodes[0].Status != dag.Failed || got.Nodes[2].Status != dag.Blocked || got.Nodes[3].Status != dag.Blocked || got.Values["e"] != 7 {
				t.Fatalf("failure=%+v", got)
			}
		})
	}
}

func TestDAGReplaySafeEntryRetriesWithParentResults(t *testing.T) {
	for _, backend := range []string{"memory", "sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cfg := preset.Memory()
			var db *gorm.DB
			if backend == "sqlite" {
				cfg = preset.SQLite(filepath.Join(t.TempDir(), "inline.db"))
			} else if backend == "postgres" {
				const prefix = "graph_inline"
				db = scenariotest.Open(t, backend, prefix+"_jobs", prefix+"_events", prefix+"_results", prefix+"_groups", prefix+"_children", prefix+"_cancellations", prefix+"_dag_runs", prefix+"_dag_nodes", prefix+"_dag_edges")
				cfg = preset.SQL(gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: prefix + "_jobs"}}, prefix)
			}
			cfg.Resources = scheduler.ResourceConfig{CPUSlots: 2, LiveSlots: 3}
			cfg.ConfigureWorker = func(_ stepharbor.WorkerInfo, w *worker.Config) error {
				w.Recovery.BaseDelay = 5 * time.Millisecond
				return nil
			}
			app, err := stepharbor.Open(ctx, cfg)
			must(t, err)
			defer app.Abort()
			slow := make(chan struct{})
			fast := make(chan struct{}, 1)
			unblock := sync.OnceFunc(func() { close(slow) })
			defer unblock()
			type task = dag.Task[int, int]
			child, err := workflow.Build(workflow.Spec[task, int]{
				Codec: recordcodec.RecordOptions{}, Name: "inline-child", Version: "1", Start: "add",
				Result: func(s task) int { return s.Input },
				Steps: map[string]workflow.Step[task]{"add": {
					ReplaySafe: true,
					Run: func(ctx context.Context, info workflow.StepContext, s task) (workflow.Outcome[task], error) {
						if s.GraphID == "rolling" && s.ID == "slow" {
							select {
							case <-slow:
							case <-ctx.Done():
								return workflow.Outcome[task]{}, ctx.Err()
							}
						}
						if s.GraphID == "rolling" && s.ID == "child" {
							fast <- struct{}{}
						}
						if s.Input < 0 || info.Generation != 0 {
							return workflow.Outcome[task]{}, recovery.Permanent(errors.New("invalid input or separate checkpoint"))
						}
						for _, parent := range s.Parents {
							s.Input += parent.Value
						}
						if s.ID == "sum" && info.Attempt == 1 {
							return workflow.Outcome[task]{}, errors.New("transient test failure")
						}
						return workflow.Complete(s), nil
					},
				}},
			})
			must(t, err)
			h, err := stepharbor.BindDAG(app, "inline-graph", "1", dag.Limits{MaxNodes: 4, MaxParallel: 2}, child)
			must(t, err)
			must(t, app.Start(ctx))
			out, err := h.Run(ctx, "graph", []dag.Node[int]{
				{ID: "ok", Input: 4}, {ID: "bad", Input: -1},
				{ID: "blocked", Input: 9, DependsOn: []string{"ok", "bad"}},
				{ID: "sum", Input: 5, DependsOn: []string{"ok"}},
			})
			must(t, err)
			if !out.Done() || out.InFlight != 0 || out.Values["sum"] != 9 || len(out.Values) != 2 ||
				out.Nodes[1].Status != dag.Failed || out.Nodes[2].Status != dag.Blocked {
				t.Fatalf("outcome after retry: %+v", out)
			}
			if db != nil {
				var queued int64
				must(t, db.Table("graph_inline_jobs").Count(&queued).Error)
				if queued != 1 {
					t.Fatalf("leased graph created %d queue jobs", queued)
				}
				must(t, h.Submit(ctx, "rolling", []dag.Node[int]{{ID: "slow"}, {ID: "first", Input: 4}, {ID: "child", Input: 5, DependsOn: []string{"first"}}}))
				select {
				case <-fast:
				case <-ctx.Done():
					t.Fatal("ready branch waited for an unrelated running task")
				}
				unblock()
				result, err := h.Await(ctx, "rolling")
				must(t, err)
				if !result.Done() || result.Values["child"] != 9 {
					t.Fatal(result)
				}
			}
		})
	}
}

func TestDAGGraphLeaseRestartsFromCheckpoint(t *testing.T) {
	t.Run("memory", func(t *testing.T) { testDAGGraphLeaseRestartsFromCheckpoint(t, "memory") })
	testBatchLeaseBackends(t, testDAGGraphLeaseRestartsFromCheckpoint)
}

func testDAGGraphLeaseRestartsFromCheckpoint(t *testing.T, backend string) {
	const prefix = "lease_restart"
	var base stepharbor.Config
	var inspect queue.JobInspector
	if backend == "memory" {
		// Reopen the application over the same process-local transaction domain.
		store, err := memoryqueue.New()
		must(t, err)
		join := store.Joins()
		base = preset.New(stepharbor.CustomStorage(func(context.Context) (stepharbor.StorageAdapter, error) {
			return stepharbor.StorageAdapter{Base: store, Child: join.ChildStore(), Join: join, Tree: join, Graph: store.Graphs()}, nil
		}))
		inspect = store
	} else {
		var redisStore redisqueue.Store
		base, _, redisStore = leaseTestStorage(t, backend, prefix)
		if redisStore.Client != nil {
			inspect = redisStore
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	var firstCalls, childCalls, blockedCalls atomic.Int32
	started := make(chan struct{}, 1)
	resume := make(chan struct{})
	type task = dag.Task[int, int]
	plan, err := workflow.Flow(recordcodec.RecordOptions{}, "lease-node", "1", func(s task) int { return s.Input },
		workflow.Compute("sum", func(ctx context.Context, s task) (task, error) {
			switch s.ID {
			case "reject":
				return s, recovery.Permanent(errors.New("failed node"))
			case "blocked":
				blockedCalls.Add(1)
				return s, nil
			case "independent":
				return s, nil
			}
			if s.ID == "root" {
				firstCalls.Add(1)
				return s, nil
			}
			if childCalls.Add(1) == 1 {
				started <- struct{}{}
			}
			select {
			case <-ctx.Done():
				return s, ctx.Err()
			case <-resume:
			}
			s.Input += s.Parents[0].Value
			return s, nil
		}))
	must(t, err)
	open := func() (*stepharbor.App, *stepharbor.GraphHandle[int, int]) {
		cfg := base
		cfg.ConfigureWorker = func(_ stepharbor.WorkerInfo, w *worker.Config) error {
			w.Lease = 450 * time.Millisecond
			return nil
		}
		app, err := stepharbor.Open(ctx, cfg)
		must(t, err)
		h, err := stepharbor.BindDAG(app, "lease-graph", "1", dag.Limits{MaxNodes: 3, MaxParallel: 2}, plan)
		must(t, err)
		must(t, app.Start(ctx))
		return app, h
	}
	first, h := open()
	defer first.Abort()
	must(t, h.Submit(ctx, "restart", []dag.Node[int]{{ID: "root", Input: 3}, {ID: "child", Input: 6, DependsOn: []string{"root"}}}))
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("unfinished child did not start")
	}
	for {
		partial, err := h.PartialResult(ctx, "restart")
		must(t, err)
		if partial.Values["root"] == 3 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("completed root was not checkpointed")
		case <-time.After(5 * time.Millisecond):
		}
	}
	must(t, first.Abort())
	close(resume)
	second, h := open()
	defer second.Abort()
	result, err := h.Await(ctx, "restart")
	must(t, err)
	if result.Values["child"] != 9 || firstCalls.Load() != 1 || childCalls.Load() != 2 {
		t.Fatalf("takeover executed the wrong tasks: results=%v root=%d child=%d", result.Values, firstCalls.Load(), childCalls.Load())
	}
	if inspect != nil {
		_, err := inspect.InspectJob(ctx, "dag-run:"+h.RunID("restart"))
		must(t, err)
	}
	failedResult, err := h.Run(ctx, "failure", []dag.Node[int]{
		{ID: "reject"}, {ID: "blocked", DependsOn: []string{"reject"}}, {ID: "independent", Input: 4},
	})
	must(t, err)
	if !failedResult.Done() || failedResult.Nodes[0].Status != dag.Failed || failedResult.Nodes[1].Status != dag.Blocked ||
		failedResult.Values["independent"] != 4 || blockedCalls.Load() != 0 {
		t.Fatalf("invalid failure propagation: %+v", failedResult)
	}
	must(t, h.Create(ctx, "appendable", []dag.Node[int]{{ID: "root", Input: 2}}))
	must(t, h.Append(ctx, "appendable", []dag.Node[int]{{ID: "child", Input: 4, DependsOn: []string{"root"}}}))
	must(t, h.Seal(ctx, "appendable"))
	appended, err := h.Await(ctx, "appendable")
	must(t, err)
	if appended.Values["child"] != 6 {
		t.Fatal(appended)
	}
	if inspect != nil {
		_, err := inspect.InspectJob(ctx, "dag-run:"+h.RunID("appendable"))
		if !errors.Is(err, queue.ErrJobNotFound) {
			t.Fatalf("unexpected graph lease lookup for appendable DAG: %v", err)
		}
	}
}

type graphAdmission struct {
	ID string `gorm:"primaryKey"`
}

func TestDAGSubmitSQLAtomic(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			db := scenariotest.Open(t, backend, "graph_admissions", "graph_submit_jobs", "graph_submit_events", "graph_submit_results", "graph_submit_groups", "graph_submit_children", "graph_submit_cancellations", "graph_submit_dag_runs", "graph_submit_dag_nodes", "graph_submit_dag_edges")
			must(t, db.AutoMigrate(&graphAdmission{}))
			app, err := stepharbor.Open(ctx, preset.SQL(gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: "graph_submit_jobs", Events: "graph_submit_events", Results: "graph_submit_results"}}, "graph_submit", preset.WithWorkers(1)))
			must(t, err)
			defer app.Close()
			type task = dag.Task[int, int]
			child, err := workflow.Flow(recordcodec.RecordOptions{}, "admission-child", "1", func(s task) int { return s.Input }, workflow.Compute("run", func(_ context.Context, s task) (task, error) { return s, nil }))
			must(t, err)
			h, err := stepharbor.BindDAG(app, "admission-graph", "1", dag.Limits{MaxNodes: 4, MaxParallel: 1}, child)
			must(t, err)
			must(t, app.Start(ctx))
			write := func(id string) func(*gorm.DB) error {
				return func(tx *gorm.DB) error { return tx.Create(&graphAdmission{ID: id}).Error }
			}
			nodes := []dag.Node[int]{{ID: "a", Input: 5}}
			sentinel := errors.New("abort admission")
			err = h.Submit(ctx, "callback-error", nodes, gormqueue.Write(func(tx *gorm.DB) error {
				if err := write("callback-error")(tx); err != nil {
					return err
				}
				return sentinel
			}))
			if !errors.Is(err, sentinel) {
				t.Fatal(err)
			}
			err = h.Submit(ctx, "missing-parent", []dag.Node[int]{{ID: "a", DependsOn: []string{"missing"}}}, gormqueue.Write(write("missing-parent")))
			if err == nil {
				t.Fatal("invalid graph admitted")
			}
			for _, id := range []string{"callback-error", "missing-parent"} {
				if _, err := h.Snapshot(ctx, id); !errors.Is(err, dag.ErrGraphAbsent) {
					t.Fatalf("graph persisted after rollback: %v", err)
				}
				var count int64
				must(t, db.Model(&graphAdmission{}).Where("id = ?", id).Count(&count).Error)
				if count != 0 {
					t.Fatal("domain write survived rollback")
				}
			}
			must(t, h.Submit(ctx, "accepted", nodes, gormqueue.Write(write("accepted"))))
			if err := h.Submit(ctx, "accepted", nodes, gormqueue.Write(write("duplicate"))); !errors.Is(err, dag.ErrGraphExists) {
				t.Fatalf("duplicate graph: %v", err)
			}
			var count int64
			must(t, db.Model(&graphAdmission{}).Count(&count).Error)
			if count != 1 {
				t.Fatalf("unexpected admission count %d", count)
			}
			got, err := h.Await(ctx, "accepted")
			must(t, err)
			if !got.Done() || got.Values["a"] != 5 {
				t.Fatalf("graph result=%+v", got)
			}
		})
	}
}
