package redis

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
)

func TestKeepCheckpointRedis(t *testing.T) {
	s := batchTestStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	payload := bytes.Repeat([]byte{0, 255, 128, 1}, 16384)
	if err := s.Transact(ctx, func(tx queue.Transaction) error {
		return s.Enqueue(ctx, tx, queue.Job{ID: "keep", Kind: "a", Version: "1", Subject: "test", Payload: payload, ReadyAt: time.Now()})
	}); err != nil {
		t.Fatal(err)
	}
	claim := func(kind string) queue.Job {
		j, err := s.Claim(ctx, kind, "1", 1, time.Minute)
		if err != nil || len(j) != 1 || !bytes.Equal(j[0].Payload, payload) {
			t.Fatalf("claim kind=%s len=%d err=%v", kind, len(j), err)
		}
		return j[0]
	}
	j := claim("a")
	if err := s.Apply(ctx, j, queue.Transition{Next: "b", Payload: j.Payload, KeepPayload: true}); err != nil {
		t.Fatal(err)
	}
	j = claim("b")
	stale := j
	stale.Fence++
	errs := s.ApplyBatch(ctx, []queue.ApplyItem{
		{Job: stale, Transition: queue.Transition{Next: "wrong", Payload: stale.Payload, KeepPayload: true}},
		{Job: j, Transition: queue.Transition{Next: "c", Payload: j.Payload, KeepPayload: true}},
	})
	if len(errs) != 2 || !errors.Is(errs[0], queue.ErrLeaseLost) || errs[1] != nil {
		t.Fatal(errs)
	}
	j = claim("c")
	if err := s.Apply(ctx, j, queue.Transition{Wait: &queue.Wait{Key: "wait", Deadline: time.Now().Add(-time.Second)}, Payload: j.Payload, KeepPayload: true}); err != nil {
		t.Fatal(err)
	}
	j = claim("c")
	if err := s.Apply(ctx, j, queue.Transition{Complete: true}); err != nil {
		t.Fatal(err)
	}
}
