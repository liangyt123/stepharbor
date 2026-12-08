package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	"github.com/liangyt123/stepharbor/plugins/harness"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	redisqueue "github.com/liangyt123/stepharbor/plugins/storage/redis"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/recovery"
	"github.com/liangyt123/stepharbor/src/worker"
	"github.com/redis/go-redis/v9"
)

type agentStore interface {
	queue.Store
	queue.Events
	queue.ResultReader
}

type modelFunc func(context.Context, harness.AgentState) (harness.Action, error)

func (f modelFunc) Next(ctx context.Context, s harness.AgentState) (harness.Action, error) {
	return f(ctx, s)
}

type retryTool struct {
	harness.Tool
	injected atomic.Int64
}

func (t *retryTool) Execute(ctx context.Context, key string, a harness.Action) (string, error) {
	out, err := t.Tool.Execute(ctx, key, a)
	if err == nil && strings.HasPrefix(key, "retry:") && a.Kind == "publish" && t.injected.Add(1) == 1 {
		return "", errors.New("simulated lost tool response after durable commit")
	}
	return out, err
}

func agentFixture(t *testing.T, backend string) (agentStore, harness.Tool, func() int64) {
	t.Helper()
	if backend == "redis" {
		addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
		if addr == "" {
			t.Skip("requires Redis")
		}
		client := redis.NewClient(&redis.Options{Addr: addr})
		prefix := fmt.Sprintf("agent-scenario-%d", time.Now().UnixNano())
		root := "stepharbor:store:v3:" + base64.RawURLEncoding.EncodeToString([]byte(prefix))
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			defer client.Close()
			var cursor uint64
			for {
				keys, next, err := client.Scan(ctx, cursor, root+":*", 512).Result()
				if err != nil {
					t.Error(err)
					break
				}
				if len(keys) > 0 {
					if err := client.Unlink(ctx, keys...).Err(); err != nil {
						t.Error(err)
						break
					}
				}
				cursor = next
				if cursor == 0 {
					break
				}
			}
			if err := client.Unlink(ctx, prefix+":tool-receipts").Err(); err != nil {
				t.Error(err)
			}
		})
		return redisqueue.Store{Client: client, Prefix: prefix, Wakeup: &queue.Wakeup{}}, RedisTool{client, prefix}, func() int64 {
			n, err := client.HLen(context.Background(), prefix+":tool-receipts").Result()
			if err != nil {
				t.Error(err)
			}
			return n
		}
	}
	db := scenariotest.Open(t, backend, &toolReceipt{}, "agent_test_jobs", "agent_test_events", "agent_test_results")
	store := gormqueue.Store{DB: db, Wakeup: &queue.Wakeup{}, Tables: queue.TableNames{Jobs: "agent_test_jobs", Events: "agent_test_events", Results: "agent_test_results"}}
	if err := db.AutoMigrate(&toolReceipt{}); err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureTables(context.Background()); err != nil {
		t.Fatal(err)
	}
	return store, SQLTool{db}, func() int64 {
		var n int64
		if err := db.Model(&toolReceipt{}).Count(&n).Error; err != nil {
			t.Error(err)
		}
		return n
	}
}

func TestAgentHarnessScenario(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			persistence := scenariotest.TrackPersistence(t, "agent-harness", backend)
			store, tool, count := agentFixture(t, backend)
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			rt := &retryTool{Tool: tool}
			requested := make(chan [2]string, 256)
			model := modelFunc(func(ctx context.Context, s harness.AgentState) (harness.Action, error) {
				switch s.Task {
				case "blocked":
					return harness.Action{Kind: "shell", Input: "not allowed"}, nil
				case "budget":
					return harness.Action{Kind: "lookup", Input: "again"}, nil
				default:
					return (MockModel{}).Next(ctx, s)
				}
			})
			ask := func(_ context.Context, id, key string, _ harness.Action) error {
				select {
				case requested <- [2]string{id, key}:
				default:
				}
				return nil
			}
			plan, err := buildHarness(model, rt, ask, 10*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			startWorker := func() func() {
				runCtx, stop := context.WithCancel(ctx)
				w, err := plan.NewWorker(store, store, scenariotest.PersistenceVariant(t, worker.Config{Concurrency: 8, Performance: worker.Throughput, ObservePersistence: persistence, Poll: 100 * time.Millisecond,
					Recovery: recovery.Policy{MaxAttempts: 4, BaseDelay: 5 * time.Millisecond, MaxDelay: 20 * time.Millisecond},
					OnError:  func(err error) { t.Error(err) }}))
				if err != nil {
					t.Fatal(err)
				}
				done := make(chan struct{})
				go func() { defer close(done); w.Run(runCtx) }()
				return func() { stop(); <-done }
			}
			enqueue := func(id, task string, turns int) {
				t.Helper()
				if err := store.Transact(ctx, func(tx queue.Transaction) error {
					return plan.Enqueue(ctx, store, tx, id, "test", harness.AgentState{Task: task, MaxTurns: turns}, time.Now())
				}); err != nil {
					t.Fatal(err)
				}
			}
			result := func(id, want string) harness.AgentResult {
				t.Helper()
				out, err := plan.AwaitResult(ctx, store, id, 500*time.Millisecond)
				if err != nil || out.Status != want {
					t.Fatalf("%s: status=%s want=%s err=%v", id, out.Status, want, err)
				}
				return out
			}
			approve := func(id, key string, yes bool) {
				t.Helper()
				body := []byte(fmt.Sprintf("{\"approved\":%t}", yes))
				for range 2 {
					if err := store.Transact(ctx, func(tx queue.Transaction) error { return store.EmitEvent(ctx, tx, id, key, body) }); err != nil {
						t.Fatal(err)
					}
				}
			}
			// Stop the worker after the approval request and resume from the
			// durable checkpoint. No tool is published before approval.
			enqueue("retry", "restart test", 8)
			stop := startWorker()
			var key string
			select {
			case req := <-requested:
				key = req[1]
			case <-ctx.Done():
				stop()
				t.Fatal(ctx.Err())
			}
			stop()
			if count() != 1 {
				t.Fatal("publish happened before approval")
			}
			approve("retry", key, true)
			stop = startWorker()
			defer func() { stop() }()
			out := result("retry", "completed")
			if out.Turns != 3 || len(out.History) != 2 || rt.injected.Load() < 2 || count() != 2 {
				t.Fatalf("retry result=%+v receipts=%d attempts=%d", out, count(), rt.injected.Load())
			}
			enqueue("blocked", "blocked", 8)
			enqueue("budget", "budget", 2)
			result("blocked", "blocked")
			result("budget", "budget-exhausted")
			if count() != 4 {
				t.Fatal("blocked action executed or budget ignored")
			}
			// Concurrent approved/denied requests, repeated callbacks and
			// exact per-job tool receipts. Timeout is tested independently.
			n := scenariotest.Size(12, 120)
			began := time.Now()
			for i := 0; i < n; i++ {
				enqueue(fmt.Sprintf("load-%d", i), "research", 8)
			}
			seen := map[string]bool{}
			for len(seen) < n {
				select {
				case req := <-requested:
					if !strings.HasPrefix(req[0], "load-") || seen[req[0]] {
						continue
					}
					var i int
					_, _ = fmt.Sscanf(req[0], "load-%d", &i)
					approve(req[0], req[1], i%2 == 0)
					seen[req[0]] = true
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
			for i := 0; i < n; i++ {
				want := "denied"
				if i%2 == 0 {
					want = "completed"
				}
				result(fmt.Sprintf("load-%d", i), want)
			}
			elapsed := time.Since(began)
			if count() != int64(4+n+n/2) {
				t.Fatalf("unexpected tool receipt count %d", count())
			}
			// Exercise the real deadline path with a dedicated short-deadline
			// plan. Keep the 10s approval window for the normal load/restart
			// checks. No production timeout or measured load is shortened.
			stop()
			stop = func() {}
			plan, err = buildHarness(model, rt, ask, 250*time.Millisecond)
			if err != nil {
				t.Fatal(err)
			}
			stop = startWorker()
			enqueue("timeout", "no approval", 8)
			result("timeout", "approval-timeout")
			if count() != int64(5+n+n/2) {
				t.Fatal("timeout published a tool")
			}
			t.Logf("SCENARIO_REPORT scenario=agent-harness backend=%s jobs=%d elapsed=%s jobs_per_second=%.2f", backend, n, elapsed, float64(n)/elapsed.Seconds())
		})
	}
}

type RedisTool struct {
	Client *redis.Client
	Prefix string
}

var toolScript = redis.NewScript(`
local existing=redis.call('HGET',KEYS[1],ARGV[1])
if existing then
 local old=cjson.decode(existing)
 if old.input~=ARGV[2] then return redis.error_reply('TOOL_CONFLICT') end
 return old.output
end
redis.call('HSET',KEYS[1],ARGV[1],cjson.encode({input=ARGV[2],output=ARGV[3]}))
return ARGV[3]
`)

func (t RedisTool) Execute(ctx context.Context, key string, a harness.Action) (string, error) {
	input, err := json.Marshal(a)
	if err != nil {
		return "", err
	}
	out, err := toolOutput(a)
	if err != nil {
		return "", err
	}
	return toolScript.Run(ctx, t.Client, []string{t.Prefix + ":tool-receipts"}, key, string(input), out).Text()
}
