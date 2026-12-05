package scheduler

import (
	"context"
	"testing"
	"time"
)

func TestShardedCPUBudgetAndBorrow(t *testing.T) {
	for _, limit := range []int{1, 3, 12, 13} {
		s := NewShardedCPU(limit)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		held := make([]int, 0, limit)
		for i := 0; i < limit; i++ {
			shard, ok := s.Acquire(ctx)
			if !ok {
				t.Fatal("idle capacity inaccessible")
			}
			held = append(held, shard)
		}
		short, stop := context.WithTimeout(ctx, time.Millisecond)
		if _, ok := s.Acquire(short); ok {
			t.Fatal("budget exceeded")
		}
		stop()
		done := make(chan int, 1)
		go func() {
			shard, ok := s.Acquire(ctx)
			if !ok {
				shard = -1
			}
			done <- shard
		}()
		s.Release(held[0])
		select {
		case shard := <-done:
			if shard != held[0] {
				t.Fatal("failed to borrow available shard")
			}
			s.Release(shard)
		case <-ctx.Done():
			t.Fatal("blocked despite available slot")
		}
		for _, shard := range held[1:] {
			s.Release(shard)
		}
		if s.Used() != 0 {
			t.Fatal("permit leak")
		}
		cancel()
	}
}
