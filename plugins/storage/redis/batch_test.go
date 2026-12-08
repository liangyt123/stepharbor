package redis

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/redis/go-redis/v9"
)

func batchTestStore(t testing.TB) Store {
	t.Helper()
	addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
	if addr == "" {
		t.Skip("requires Redis")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	store := Store{Client: client, Prefix: fmt.Sprintf("batch-%d", time.Now().UnixNano())}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		iter := client.Scan(ctx, 0, store.root()+":*", 0).Iterator()
		for iter.Next(ctx) {
			_ = client.Unlink(ctx, iter.Val()).Err()
		}
		_ = client.Close()
	})
	return store
}

func enqueueBatch(t testing.TB, ctx context.Context, store Store, start, count int) []queue.Job {
	t.Helper()
	err := store.Transact(ctx, func(tx queue.Transaction) error {
		for i := 0; i < count; i++ {
			if err := store.Enqueue(ctx, tx, queue.Job{ID: fmt.Sprint(start + i), Kind: "bench", Version: "1", Subject: "test", Payload: []byte{0, 255}, ReadyAt: time.Now()}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := store.Claim(ctx, "bench", "1", count, time.Minute)
	if err != nil || len(jobs) != count {
		t.Fatalf("claimed=%d err=%v", len(jobs), err)
	}
	return jobs
}

func TestApplyBatchIndependentFences(t *testing.T) {
	store := batchTestStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	jobs := enqueueBatch(t, ctx, store, 0, 3)
	stale := jobs[1]
	stale.Fence++
	items := []queue.ApplyItem{
		{Job: jobs[0], Transition: queue.Transition{Complete: true, Result: []byte(`"ok"`)}},
		{Job: stale, Transition: queue.Transition{Complete: true}},
		{Job: jobs[2], Transition: queue.Transition{Next: "other", Payload: []byte{0, 255, 128}}},
	}
	errs := store.ApplyBatch(ctx, items)
	if len(errs) != 3 || errs[0] != nil || !errors.Is(errs[1], queue.ErrLeaseLost) || errs[2] != nil {
		t.Fatalf("batch errors: %v", errs)
	}
	var result string
	if err := store.LoadResult(ctx, jobs[0].ID, &result, recordcodec.UnmarshalRecord); err != nil || result != "ok" {
		t.Fatalf("result=%q err=%v", result, err)
	}
	if err := store.Renew(ctx, jobs[1], time.Minute); err != nil {
		t.Fatal(err)
	}
	next, err := store.Claim(ctx, "other", "1", 1, time.Minute)
	if err != nil || len(next) != 1 || string(next[0].Payload) != string([]byte{0, 255, 128}) {
		t.Fatalf("next=%v err=%v", next, err)
	}
}

// Includes transaction enqueue, claim, transition and bounded cleanup for
// 32 jobs per benchmark iteration. jobs/s reports actual completed jobs.
func BenchmarkRedisDurableBatch(b *testing.B) {
	for _, pipelined := range []bool{false, true} {
		name := "single"
		if pipelined {
			name = "pipeline"
		}
		b.Run(name, func(b *testing.B) {
			store := batchTestStore(b)
			ctx := context.Background()
			const size = 32
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				jobs := enqueueBatch(b, ctx, store, i*size, size)
				items := make([]queue.ApplyItem, 0, size)
				for _, job := range jobs {
					items = append(items, queue.ApplyItem{Job: job, Transition: queue.Transition{Complete: true, Result: []byte(`"done"`)}})
				}
				if pipelined {
					for _, err := range store.ApplyBatch(ctx, items) {
						if err != nil {
							b.Fatal(err)
						}
					}
				} else {
					for _, item := range items {
						if err := store.Apply(ctx, item.Job, item.Transition); err != nil {
							b.Fatal(err)
						}
					}
				}
				if _, err := store.PurgeCompleted(ctx, time.Now().Add(time.Second), size); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(b.N*size)/b.Elapsed().Seconds(), "jobs/s")
		})
	}
}
