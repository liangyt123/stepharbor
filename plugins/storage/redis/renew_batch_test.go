package redis

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
)

func TestPipelinedRenewBatch(t *testing.T) {
	s := batchTestStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	jobs := enqueueBatch(t, ctx, s, 0, 3)
	stale := jobs[1]
	stale.Fence++
	out := s.RenewBatch(ctx, []queue.Job{jobs[0], stale, jobs[2], {ID: "missing", Fence: 1}}, time.Minute)
	if len(out) != 4 || out[0] != nil || !errors.Is(out[1], queue.ErrLeaseLost) || out[2] != nil || !errors.Is(out[3], queue.ErrLeaseLost) {
		t.Fatal(out)
	}
	for _, j := range jobs {
		if err := s.Apply(ctx, j, queue.Transition{Complete: true}); err != nil {
			t.Fatal(err)
		}
	}
}
