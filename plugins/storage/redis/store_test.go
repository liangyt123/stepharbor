package redis

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestStoreIntegration(t *testing.T) {
	addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
	if addr == "" {
		t.Skip("set STEPHARBOR_REDIS_TEST_ADDR to a standalone test Redis")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client := redis.NewClient(&redis.Options{Addr: addr})
	defer client.Close()
	store := Store{Client: client, Prefix: fmt.Sprintf("integration-%d", time.Now().UnixNano())}
	defer func() {
		cleanup, done := context.WithTimeout(context.Background(), 2*time.Second)
		defer done()
		iter := client.Scan(cleanup, 0, store.root()+":*", 0).Iterator()
		var keys []string
		for iter.Next(cleanup) {
			keys = append(keys, iter.Val())
		}
		if len(keys) > 0 {
			_ = client.Del(cleanup, keys...).Err()
		}
	}()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	wantError := func(got, want error) {
		t.Helper()
		if !errors.Is(got, want) {
			t.Fatalf("error = %v, want %v", got, want)
		}
	}
	enqueue := func(tx queue.Transaction, id string) error {
		return store.Enqueue(ctx, tx, queue.Job{
			ID: id, Kind: "demo.review.start", Version: "1", Subject: "person",
			Payload: []byte{0, 255}, ReadyAt: time.Now(), TraceParent: "example-trace",
		})
	}
	emit := func(id, payload string) error {
		return store.Transact(ctx, func(tx queue.Transaction) error {
			return store.EmitEvent(ctx, tx, id, "approval", []byte(payload))
		})
	}
	claim := func(kind, version string, lease time.Duration) []queue.Job {
		t.Helper()
		items, err := store.Claim(ctx, kind, version, 5, lease)
		must(err)
		return items
	}
	one := func(items []queue.Job) queue.Job {
		t.Helper()
		if len(items) != 1 {
			t.Fatalf("claimed %d jobs, want one", len(items))
		}
		return items[0]
	}

	abort := errors.New("abort")
	wantError(store.Transact(ctx, func(tx queue.Transaction) error {
		if err := enqueue(tx, "aborted"); err != nil {
			return err
		}
		return abort
	}), abort)
	wantError(store.Transact(ctx, func(tx queue.Transaction) error {
		if err := enqueue(tx, "invalid-commit"); err != nil {
			return err
		}
		return store.EmitEvent(ctx, tx, "missing", "approval", nil)
	}), ErrJobMissing)
	if items := claim("demo.*", "1", time.Second); len(items) != 0 {
		t.Fatalf("aborted transaction exposed jobs: %+v", items)
	}

	must(store.Transact(ctx, func(tx queue.Transaction) error {
		return enqueue(tx, "early-callback")
	}))
	if items := claim("demo.*", "2", time.Second); len(items) != 0 {
		t.Fatalf("wrong version claims: %+v", items)
	}
	first := one(claim("demo.review.start", "1", 40*time.Millisecond))
	if first.TraceParent != "example-trace" || string(first.Payload) != string([]byte{0, 255}) {
		t.Fatalf("stored job lost trace or binary payload: %+v", first)
	}
	stored, err := client.HGet(ctx, store.root()+":payloads", first.ID).Bytes()
	must(err)
	if string(stored) != string(first.Payload) {
		t.Fatal("checkpoint is not stored as native binary")
	}
	meta, err := client.HGet(ctx, store.root()+":jobs", first.ID).Result()
	must(err)
	if strings.Contains(meta, `"payload"`) || strings.Contains(meta, `"result"`) {
		t.Fatalf("metadata contains payload: %s", meta)
	}
	var leaseHolder queue.Job
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if jobs := claim("demo.review.*", "1", time.Second); len(jobs) != 0 {
			leaseHolder = one(jobs)
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if leaseHolder.Attempt != 2 || leaseHolder.Fence <= first.Fence {
		t.Fatalf("expired claim was not recovered: %+v", leaseHolder)
	}
	wantError(store.Renew(ctx, first, time.Second), queue.ErrLeaseLost)
	wantError(store.Apply(ctx, first, queue.Transition{Complete: true}), queue.ErrLeaseLost)
	must(store.Renew(ctx, leaseHolder, time.Second))
	stored, err = client.HGet(ctx, store.root()+":payloads", first.ID).Bytes()
	must(err)
	if string(stored) != string(first.Payload) {
		t.Fatal("renew changed checkpoint")
	}
	must(emit(first.ID, "yes"))
	must(store.Transact(ctx, func(tx queue.Transaction) error {
		return store.EmitEvent(ctx, tx, first.ID, "binary", []byte{0, 255, 128, 10})
	}))
	binaryEvent, err := store.Event(ctx, first.ID, "binary", time.Now().Add(time.Second))
	must(err)
	if string(binaryEvent) != string([]byte{0, 255, 128, 10}) {
		t.Fatal("binary callback corrupted")
	}
	wait := time.Now().Add(time.Second)
	must(store.Apply(ctx, leaseHolder, queue.Transition{Wait: &queue.Wait{Key: "approval", Deadline: wait}}))
	resumed := one(claim("demo.*", "1", time.Second))
	event, err := store.Event(ctx, resumed.ID, resumed.WaitKey, resumed.WaitUntil)
	must(err)
	if string(event) != "yes" || resumed.Attempt != 1 {
		t.Fatalf("unexpected resumed job or event: %+v %q", resumed, event)
	}
	must(store.Apply(ctx, resumed, queue.Transition{Complete: true, Result: []byte(`"approved"`)}))
	if client.HExists(ctx, store.root()+":payloads", resumed.ID).Val() {
		t.Fatal("completed checkpoint not removed")
	}
	storedResult, err := client.HGet(ctx, store.root()+":results", resumed.ID).Result()
	must(err)
	if storedResult != `"approved"` {
		t.Fatal("result is not native bytes")
	}
	var result string
	must(store.LoadResult(ctx, resumed.ID, &result, recordcodec.UnmarshalRecord))
	if result != "approved" {
		t.Fatalf("result = %q", result)
	}
	must(emit(first.ID, "yes"))
	wantError(emit(first.ID, "no"), ErrEventConflict)

	must(store.Transact(ctx, func(tx queue.Transaction) error {
		return enqueue(tx, "retry")
	}))
	job := one(claim("demo.*", "1", time.Second))
	must(store.Retry(ctx, job, time.Now().Add(60*time.Millisecond), errors.New("transient")))
	wantError(store.Fail(ctx, job, errors.New("stale")), queue.ErrLeaseLost)
	time.Sleep(70 * time.Millisecond)
	job = one(claim("demo.*", "1", time.Second))
	must(store.Fail(ctx, job, errors.New("terminal")))
	failed, err := store.Failed(ctx, "demo.*", "1", "", 5)
	must(err)
	if len(failed) != 1 || failed[0].ID != job.ID || failed[0].Attempt != 2 {
		t.Fatalf("unexpected failed jobs: %+v", failed)
	}
	must(store.ReplayFailed(ctx, "demo.*", "1", job.ID, time.Now()))
	job = one(claim("demo.*", "1", time.Second))
	if job.Attempt != 1 || job.ReplayCount != 1 {
		t.Fatalf("unexpected replay counters: %+v", job)
	}
	wantError(store.Apply(ctx, job, queue.Transition{Complete: true, Effect: func(queue.Transaction) error {
		t.Error("unsupported effect executed")
		return nil
	}}), ErrUnsupportedEffect)
	must(store.Apply(ctx, job, queue.Transition{Next: "demo.done", Payload: []byte("next")}))
	if jobs := claim("demo.review.*", "1", time.Second); len(jobs) != 0 {
		t.Fatalf("old kind still indexed after transition: %+v", jobs)
	}
	job = one(claim("demo.done", "1", time.Second))
	if string(job.Payload) != "next" || job.Attempt != 1 {
		t.Fatalf("unexpected next-step state: %+v", job)
	}
	deadline = time.Now().Add(-time.Second)
	must(store.Apply(ctx, job, queue.Transition{Wait: &queue.Wait{Key: "approval", Deadline: deadline}}))
	wantError(emit(job.ID, "too late"), ErrEventLate)
	_, err = store.Event(ctx, job.ID, "approval", deadline)
	wantError(err, queue.ErrEventPending)
	_, err = store.EventWithDeadline(ctx, job.ID, "approval", deadline)
	wantError(err, queue.ErrEventExpired)
	_, err = store.EventWithDeadline(ctx, job.ID, "approval", time.Now().Add(time.Second))
	wantError(err, queue.ErrEventPending)

	// A target key type error must leave the original task and lease indexed.
	{
		must(store.Transact(ctx, func(tx queue.Transaction) error {
			return enqueue(tx, "index-error")
		}))
		leased := one(claim("demo.review.start", "1", time.Second))
		target := store.root() + `:active:["1","demo.index-target"]`
		must(client.Set(ctx, target, "wrong type", 0).Err())
		change := queue.Transition{Next: "demo.index-target"}
		wantError(store.Apply(ctx, leased, change), ErrInvalidKeyType)
		remaining, err := client.ZScore(ctx, store.root()+`:active:["1","demo.review.start"]`, leased.ID).Result()
		must(err)
		if int64(remaining) != leased.LeaseUntil.UnixMilli() {
			t.Fatalf("original index changed: %v", remaining)
		}
		must(client.Del(ctx, target).Err())
		must(store.Apply(ctx, leased, change))
		if got := one(claim("demo.index-target", "1", time.Second)); got.ID != leased.ID {
			t.Fatalf("claimed %q after recovering %q", got.ID, leased.ID)
		}
	}

	// Retrying the same claim must return the original lease.
	{
		must(store.Transact(ctx, func(tx queue.Transaction) error {
			for _, id := range []string{"receipt-a", "receipt-b"} {
				if err := enqueue(tx, id); err != nil {
					return err
				}
			}
			return nil
		}))
		req := request{ClaimID: "simulated-lost-response", Kind: "demo.review.start", Version: "1", Limit: 1, Lease: 1000}
		jobs, err := store.list(ctx, "claim", req)
		must(err)
		first := one(jobs)
		jobs, err = store.list(ctx, "claim", req)
		must(err)
		again := one(jobs)
		if again.ID != first.ID || again.Fence != first.Fence || again.Attempt != first.Attempt {
			t.Fatalf("retry changed claim from %+v to %+v", first, again)
		}
		other := one(claim(req.Kind, req.Version, time.Second))
		if other.ID == first.ID {
			t.Fatal("new claim reissued an active lease")
		}
		must(store.Apply(ctx, first, queue.Transition{Complete: true}))
		jobs, err = store.list(ctx, "claim", req)
		must(err)
		if len(jobs) != 0 {
			t.Fatalf("stale receipt reissued a completed job: %+v", jobs)
		}
	}
}
