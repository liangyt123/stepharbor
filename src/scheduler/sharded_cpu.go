package scheduler

import (
	"context"
	"sync/atomic"
)

// ShardedCPU splits a fixed budget across four channels. Idle shards can
// serve any task; callers must release the actual acquired shard.
type ShardedCPU struct {
	slots [4]chan struct{}
	next  atomic.Uint64
}

func NewShardedCPU(limit int) *ShardedCPU {
	if limit < 1 {
		panic("invalid CPU limit")
	}
	s := &ShardedCPU{}
	for i := range s.slots {
		n := limit / 4
		if i < limit%4 {
			n++
		}
		if n > 0 {
			s.slots[i] = make(chan struct{}, n)
		}
	}
	return s
}

func (s *ShardedCPU) Acquire(ctx context.Context) (int, bool) {
	if ctx.Err() != nil {
		return -1, false
	}
	preferred := int(s.next.Add(1) % 4)
	for i := 0; i < 4; i++ {
		shard := (preferred + i) % 4
		select {
		case s.slots[shard] <- struct{}{}:
			return shard, true
		default:
		}
	}
	select {
	case <-ctx.Done():
		return -1, false
	case s.slots[0] <- struct{}{}:
		return 0, true
	case s.slots[1] <- struct{}{}:
		return 1, true
	case s.slots[2] <- struct{}{}:
		return 2, true
	case s.slots[3] <- struct{}{}:
		return 3, true
	}
}

func (s *ShardedCPU) Release(shard int) {
	<-s.slots[shard]
}

func (s *ShardedCPU) Used() int {
	n := 0
	for _, ch := range s.slots {
		n += len(ch)
	}
	return n
}
