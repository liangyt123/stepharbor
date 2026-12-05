package discovery

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"stepharbor/internal/scenariotest"
	"stepharbor/src/orchestration"
	"stepharbor/src/queue"
	redisqueue "stepharbor/src/queue/redis"
	"stepharbor/src/worker"
)

func TestScientificDiscoveryRedisScenario(t *testing.T) {
	addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
	if addr == "" {
		t.Skip("requires Redis")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	defer client.Close()
	for _, n := range []int{10, scenariotest.Size(100, 1000)} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			base := redisqueue.Store{Client: client, Prefix: fmt.Sprintf("discovery-%d-%d", n, time.Now().UnixNano())}
			orch := orchestration.Redis{Base: base}
			parent, _, err := plans(orch)
			if err != nil {
				t.Fatal(err)
			}
			id := "research"
			if err := base.Transact(ctx, func(tx queue.Transaction) error {
				return parent.Enqueue(ctx, base, tx, id, "science", research{Count: n}, time.Now())
			}); err != nil {
				t.Fatal(err)
			}
			jobs, err := base.Claim(ctx, "research.*", "1", 1, time.Minute)
			if err != nil || len(jobs) != 1 {
				t.Fatalf("parent claim %v %v", jobs, err)
			}
			h, err := parent.Handler(base)
			if err != nil {
				t.Fatal(err)
			}
			change, err := h(ctx, jobs[0])
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			if err := base.Apply(ctx, jobs[0], change); err != nil {
				t.Fatal(err)
			}
			if err := base.Apply(ctx, jobs[0], change); !errors.Is(err, queue.ErrLeaseLost) {
				t.Fatalf("duplicate spawn %v", err)
			}
			restarted := orchestration.Redis{Base: base}
			p, c, err := plans(restarted)
			if err != nil {
				t.Fatal(err)
			}
			runCtx, stop := context.WithCancel(ctx)
			defer stop()
			pw, err := p.NewWorker(base, base, worker.Config{Concurrency: 2, Poll: 5 * time.Millisecond, OnError: func(e error) { t.Error(e) }})
			if err != nil {
				t.Fatal(err)
			}
			cw, err := c.NewWorker(restarted.ChildStore(), base, worker.Config{Concurrency: 12, Poll: 5 * time.Millisecond, OnError: func(e error) { t.Error(e) }})
			if err != nil {
				t.Fatal(err)
			}
			pd, cd := make(chan struct{}), make(chan struct{})
			go func() { defer close(pd); pw.Run(runCtx) }()
			go func() { defer close(cd); cw.Run(runCtx) }()
			defer func() { stop(); <-pd; <-cd }()
			for {
				result, err := p.LoadResult(ctx, base, id)
				if err == nil {
					if result.Status != "completed" || result.Best != 7 || result.Score != 0 || result.Failed != 0 {
						t.Fatalf("unexpected result %+v", result)
					}
					rows, err := restarted.Results(ctx, result.Group)
					if err != nil || len(rows) != n {
						t.Fatalf("join size %d %v", len(rows), err)
					}
					break
				}
				if !errors.Is(err, redisqueue.ErrResultMissing) {
					t.Fatal(err)
				}
				select {
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-time.After(10 * time.Millisecond):
				}
			}
			elapsed := time.Since(start)
			t.Logf("SCENARIO_REPORT scenario=scientific-discovery backend=redis children=%d elapsed=%s experiments_per_second=%.2f", n, elapsed, float64(n)/elapsed.Seconds())
		})
	}
}
