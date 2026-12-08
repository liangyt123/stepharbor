package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	"github.com/liangyt123/stepharbor/plugins/harness"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/worker"
)

// Opt-in real Agent Harness load. The model and tools are the same
// deterministic business workflow as the example. Synthetic approval
// callbacks are delivered transactionally; no external API calls occur.
// Fixed numbers of closed-loop clients expose steady demand and load changes
// without an unbounded producer backlog. All accepted jobs are drained.
func TestAgentHarnessSustained(t *testing.T) {
	if os.Getenv("STEPHARBOR_SUSTAINED_TEST") != "1" {
		t.Skip("opt-in sustained experiment")
	}
	for _, backend := range []string{"sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			store, tool, count := agentFixture(t, backend)
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
			defer cancel()
			plan, err := buildHarness(MockModel{}, tool, func(ctx context.Context, id, key string, _ harness.Action) error {
				return store.Transact(ctx, func(tx queue.Transaction) error {
					return store.EmitEvent(ctx, tx, id, key, []byte(`{"approved":true}`))
				})
			}, 15*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			began := time.Now()
			var mu sync.Mutex
			type sample struct{ Calls, Items, MinCapacity, MaxCapacity int }
			type key struct {
				second int
				op     string
			}
			samples := map[key]sample{}
			var workerErrors atomic.Int64
			var ids atomic.Int64
			cfg := scenariotest.PersistenceVariant(t, worker.Config{Concurrency: 8, Performance: worker.Auto,
				Poll: 20 * time.Millisecond, OnError: func(err error) { workerErrors.Add(1); t.Logf("worker error: %v", err) },
				ObservePersistence: func(b worker.PersistenceBatch) {
					op := "apply"
					if b.Advance {
						op = "advance"
					}
					if b.Direct {
						op = "direct_" + op
					}
					k := key{int(time.Since(began) / time.Second), op}
					mu.Lock()
					s := samples[k]
					s.Calls++
					s.Items += b.Size
					if s.MinCapacity == 0 || b.Capacity < s.MinCapacity {
						s.MinCapacity = b.Capacity
					}
					s.MaxCapacity = max(s.MaxCapacity, b.Capacity)
					samples[k] = s
					mu.Unlock()
				}})
			w, err := plan.NewWorker(store, store, cfg)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			go func() { defer close(done); w.Run(ctx) }()
			defer func() { cancel(); <-done }()
			total := 0
			for _, phase := range []struct {
				name     string
				clients  int
				duration time.Duration
			}{
				{"low", 1, 6 * time.Second}, {"high", 24, 24 * time.Second}, {"recovery", 1, 6 * time.Second},
			} {
				start := time.Now()
				end := start.Add(phase.duration)
				type result struct {
					latencies []float64
					err       error
				}
				results := make(chan result, phase.clients)
				for range phase.clients {
					go func() {
						r := result{}
						defer func() { results <- r }()
						for time.Now().Before(end) && ctx.Err() == nil {
							issued := time.Now()
							id := fmt.Sprintf("steady-%d", ids.Add(1))
							r.err = store.Transact(ctx, func(tx queue.Transaction) error {
								return plan.Enqueue(ctx, store, tx, id, "sustained", harness.AgentState{Task: "research", MaxTurns: 8}, issued)
							})
							if r.err != nil {
								return
							}
							out, e := plan.AwaitResult(ctx, store, id, 20*time.Millisecond)
							if e != nil {
								r.err = e
								return
							}
							if out.Status != "completed" || out.Turns != 3 || len(out.History) != 2 {
								r.err = fmt.Errorf("unexpected %s result: %+v", id, out)
								return
							}
							r.latencies = append(r.latencies, float64(time.Since(issued))/float64(time.Millisecond))
						}
					}()
				}
				var latencies []float64
				var firstErr error
				for range phase.clients {
					r := <-results
					if r.err != nil && firstErr == nil {
						firstErr = r.err
					}
					latencies = append(latencies, r.latencies...)
				}
				if firstErr != nil {
					t.Fatal(firstErr)
				}
				if len(latencies) == 0 || ctx.Err() != nil {
					t.Fatalf("incomplete phase %s: %v", phase.name, ctx.Err())
				}
				elapsed := time.Since(start).Seconds()
				sort.Float64s(latencies)
				p := func(p int) float64 { return latencies[(len(latencies)-1)*p/100] }
				total += len(latencies)
				report := map[string]any{"backend": backend, "phase": phase.name, "clients": phase.clients,
					"started_second": start.Sub(began).Seconds(), "elapsed_seconds": elapsed,
					"completed": len(latencies), "jobs_per_second": float64(len(latencies)) / elapsed,
					"p50_ms": p(50), "p95_ms": p(95), "p99_ms": p(99)}
				raw, _ := json.Marshal(report)
				t.Logf("SUSTAINED_REPORT %s", raw)
			}
			cancel()
			<-done
			if workerErrors.Load() != 0 || count() != int64(2*total) || ids.Load() != int64(total) {
				t.Fatalf("incorrect completion: jobs=%d issued=%d receipts=%d worker_errors=%d", total, ids.Load(), count(), workerErrors.Load())
			}
			keys := make([]key, 0, len(samples))
			for k := range samples {
				keys = append(keys, k)
			}
			sort.Slice(keys, func(i, j int) bool {
				if keys[i].second != keys[j].second {
					return keys[i].second < keys[j].second
				}
				return keys[i].op < keys[j].op
			})
			for _, k := range keys {
				s := samples[k]
				t.Logf("ROUTE_REPORT second=%d op=%s calls=%d items=%d min_capacity=%d max_capacity=%d",
					k.second, k.op, s.Calls, s.Items, s.MinCapacity, s.MaxCapacity)
			}
		})
	}
}
