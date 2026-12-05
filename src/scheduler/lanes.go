// Package scheduler provides bounded, typed resource scheduling primitives.
package scheduler

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

var ErrUnknownLane = errors.New("unknown scheduler lane")

type lane struct {
	active, waiting int // guarded by elastic.mu
	borrowed        atomic.Int64
	slots           chan struct{}
	until           atomic.Int64
	calls           atomic.Int64
	waitUS          atomic.Int64
	peak            atomic.Int64
	backpressure    atomic.Int64
}

// Lanes isolates concurrency by a caller-defined comparable key.
// Configuration is immutable after construction. It owns no goroutines
// or unbounded queue; callers must bound the number of waiting jobs.
type Lanes[K comparable] struct {
	lanes   map[K]*lane
	elastic *elasticPool
}

type elasticPool struct {
	mu          sync.Mutex
	total, used int
	waiters     int
	changed     chan struct{}
}

type Snapshot struct {
	Limit, InFlight int
	Peak, Calls     int64
	Wait            time.Duration
	Backpressure    int64
	Borrowed        int64
}

func NewLanes[K comparable](limits map[K]int) *Lanes[K] {
	l := &Lanes[K]{lanes: make(map[K]*lane, len(limits))}
	for key, n := range limits {
		if n < 1 {
			panic("scheduler lane must have positive capacity")
		}
		l.lanes[key] = &lane{slots: make(chan struct{}, n)}
	}
	return l
}

// NewElasticLanes allows a lane to borrow unused capacity above its
// baseline, without taking slots needed by other waiting lanes.
func NewElasticLanes[K comparable](total int, limits map[K]int) *Lanes[K] {
	if total < 1 {
		panic("scheduler total must be positive")
	}
	l := NewLanes(limits)
	l.elastic = &elasticPool{total: total, changed: make(chan struct{})}
	return l
}

func (p *elasticPool) notify() {
	if p.waiters == 0 {
		return
	}
	close(p.changed)
	p.changed = make(chan struct{})
}

func (l *Lanes[K]) acquireElastic(ctx context.Context, own *lane) error {
	p := l.elastic
	p.mu.Lock()
	own.waiting++
	p.waiters++
	defer func() {
		own.waiting--
		p.waiters--
		p.notify()
		p.mu.Unlock()
	}()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		free := p.total - p.used
		reserved := 0
		if own.active >= cap(own.slots) {
			for _, other := range l.lanes {
				if other == own || other.until.Load() > time.Now().UnixNano() {
					continue
				}
				need := cap(other.slots) - other.active
				if need > 0 {
					reserved += minInt(need, other.waiting)
				}
			}
		}
		if free > reserved {
			if own.active >= cap(own.slots) {
				own.borrowed.Add(1)
			}
			own.active++
			p.used++
			for n, old := int64(own.active), own.peak.Load(); n > old; old = own.peak.Load() {
				if own.peak.CompareAndSwap(old, n) {
					break
				}
			}
			return nil
		}
		changed := p.changed
		p.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-changed:
		}
		p.mu.Lock()
	}
}

func (l *Lanes[K]) releaseElastic(own *lane) {
	p := l.elastic
	p.mu.Lock()
	own.active--
	p.used--
	p.notify()
	p.mu.Unlock()
}

// Pause postpones new calls in this lane, without interrupting in-flight
// calls or occupying a permit. Concurrent feedback can only extend it.
func (l *Lanes[K]) Pause(key K, delay time.Duration) {
	p := l.lanes[key]
	if p == nil || delay <= 0 {
		return
	}
	p.backpressure.Add(1)
	until := time.Now().Add(delay).UnixNano()
	for old := p.until.Load(); until > old; old = p.until.Load() {
		if p.until.CompareAndSwap(old, until) {
			break
		}
	}
}

func (l *Lanes[K]) Snapshot(key K) Snapshot {
	p := l.lanes[key]
	if p == nil {
		return Snapshot{}
	}
	active := len(p.slots)
	if l.elastic != nil {
		l.elastic.mu.Lock()
		active = p.active
		l.elastic.mu.Unlock()
	}
	return Snapshot{Limit: cap(p.slots), InFlight: active, Peak: p.peak.Load(),
		Calls: p.calls.Load(), Wait: time.Duration(p.waitUS.Load()) * time.Microsecond,
		Backpressure: p.backpressure.Load(), Borrowed: p.borrowed.Load()}
}

// Do waits for the lane and its cooldown before invoking fn. Never holds
// a permit during cooldown, never calls fn on an already cancelled
// context, and releases the permit even if fn panics. A new Pause may
// race with a call that has just been admitted; it is not a hard barrier.
func (l *Lanes[K]) Do(ctx context.Context, key K, fn func() error) error {
	p := l.lanes[key]
	if p == nil {
		return ErrUnknownLane
	}
	start := time.Now()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if delay := time.Until(time.Unix(0, p.until.Load())); delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
			continue
		}
		if l.elastic != nil {
			if err := l.acquireElastic(ctx, p); err != nil {
				return err
			}
		} else {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case p.slots <- struct{}{}:
			}
		}
		if err := ctx.Err(); err != nil {
			l.release(p)
			return err
		}
		if p.until.Load() > time.Now().UnixNano() {
			l.release(p)
			continue
		}
		break
	}
	defer l.release(p)
	p.calls.Add(1)
	p.waitUS.Add(time.Since(start).Microseconds())
	for n, old := int64(len(p.slots)), p.peak.Load(); n > old; old = p.peak.Load() {
		if p.peak.CompareAndSwap(old, n) {
			break
		}
	}
	return fn()
}

func (l *Lanes[K]) release(p *lane) {
	if l.elastic != nil {
		l.releaseElastic(p)
	} else {
		<-p.slots
	}
}
