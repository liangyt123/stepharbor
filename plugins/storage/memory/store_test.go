package memory

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestRollbackAndCheckpointOwnership(t *testing.T) {
	ctx := context.Background()
	s, err := New()
	if err != nil {
		t.Fatal(err)
	}
	fail := errors.New("rollback")
	payload := []byte("initial")
	j := queue.Job{ID: "a", Kind: "test.run", Version: "1", Subject: "a", Payload: payload, ReadyAt: time.Now()}
	if err := s.Transact(ctx, func(tx queue.Transaction) error {
		if err := s.Enqueue(ctx, tx, j); err != nil {
			return err
		}
		return fail
	}); !errors.Is(err, fail) {
		t.Fatal(err)
	}
	if _, err := s.InspectJob(ctx, "a"); !errors.Is(err, queue.ErrJobNotFound) {
		t.Fatal(err)
	}
	if err := s.Transact(ctx, func(tx queue.Transaction) error { return s.Enqueue(ctx, tx, j) }); err != nil {
		t.Fatal(err)
	}
	payload[0] = 'X'
	claim := func() queue.Job {
		t.Helper()
		jobs, err := s.Claim(ctx, "test.*", "1", 1, time.Second)
		if err != nil || len(jobs) != 1 {
			t.Fatal(jobs, err)
		}
		return jobs[0]
	}
	a := claim()
	if string(a.Payload) != "initial" {
		t.Fatal(a)
	}
	a.Payload[0] = 'Y'
	if err := s.Retry(ctx, a, time.Now(), fail); err != nil {
		t.Fatal(err)
	}
	b := claim()
	if string(b.Payload) != "initial" {
		t.Fatal(b)
	}
	if err := s.Apply(ctx, a, queue.Transition{Complete: true}); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatal(err)
	}
	change := queue.Transition{Next: "test.next", Payload: []byte("next"), Effect: func(tx queue.Transaction) error {
		child := j
		child.ID = "child"
		if err := s.Enqueue(ctx, tx, child); err != nil {
			return err
		}
		return fail
	}}
	if _, err := s.Advance(ctx, b, change, time.Second); !errors.Is(err, fail) {
		t.Fatal(err)
	}
	if _, err := s.InspectJob(ctx, "child"); !errors.Is(err, queue.ErrJobNotFound) {
		t.Fatal(err)
	}
	change.Effect = nil
	c, err := s.Advance(ctx, b, change, time.Second)
	if err != nil || c.Generation != 1 || c.Fence != b.Fence+2 || string(c.Payload) != "next" {
		t.Fatal(c, err)
	}
	if err := s.Apply(ctx, c, queue.Transition{Complete: true, Result: []byte("42")}); err != nil {
		t.Fatal(err)
	}
	var result int
	if err := s.LoadResult(ctx, "a", &result, recordcodec.UnmarshalRecord); err != nil || result != 42 {
		t.Fatal(result, err)
	}
}

func TestClaimKeepsReadyOrderAcrossBatchSizes(t *testing.T) {
	for _, limit := range []int{1, 8, 40} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			ctx := context.Background()
			store, err := New()
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			err = store.Transact(ctx, func(tx queue.Transaction) error {
				for i := 47; i >= 0; i-- {
					id := fmt.Sprintf("%02d", i)
					kind := fmt.Sprintf("work.%d", i%2)
					ready := now.Add(-time.Hour)
					if i >= 24 {
						ready = ready.Add(-time.Minute)
					}
					if err := store.Enqueue(ctx, tx, queue.Job{ID: id, Kind: kind, Version: "1", Subject: id, ReadyAt: ready}); err != nil {
						return err
					}
				}
				if err := store.Enqueue(ctx, tx, queue.Job{ID: "future", Kind: "work.0", Version: "1", Subject: "s", ReadyAt: now.Add(time.Hour)}); err != nil {
					return err
				}
				return store.Enqueue(ctx, tx, queue.Job{ID: "other-version", Kind: "work.0", Version: "2", Subject: "s", ReadyAt: now.Add(-2 * time.Hour)})
			})
			if err != nil {
				t.Fatal(err)
			}
			jobs, err := store.Claim(ctx, "work.*", "1", limit, time.Minute)
			if err != nil || len(jobs) != limit {
				t.Fatalf("claimed %d, want %d: %v", len(jobs), limit, err)
			}
			for i, job := range jobs {
				if want := fmt.Sprintf("%02d", (i+24)%48); job.ID != want {
					t.Fatalf("job %d = %q, want %q", i, job.ID, want)
				}
			}
		})
	}
}

func BenchmarkClaimRetry(b *testing.B) {
	ctx := context.Background()
	s, err := New()
	if err != nil {
		b.Fatal(err)
	}
	if err := s.Transact(ctx, func(tx queue.Transaction) error {
		return s.Enqueue(ctx, tx, queue.Job{ID: "a", Kind: "work", Version: "1", Subject: "a", ReadyAt: time.Now(), Payload: []byte("state")})
	}); err != nil {
		b.Fatal(err)
	}
	cause := errors.New("retry")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		jobs, err := s.Claim(ctx, "work", "1", 1, time.Second)
		if err != nil || len(jobs) != 1 {
			b.Fatal(jobs, err)
		}
		if err := s.Retry(ctx, jobs[0], time.Now(), cause); err != nil {
			b.Fatal(err)
		}
	}
}
