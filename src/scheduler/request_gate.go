package scheduler

import (
	"context"
	"sync/atomic"
	"time"
)

// RequestGate bounds active and briefly waiting requests. It is useful at
// transport boundaries where parsing or decoding must wait for admission.
type RequestGate struct {
	active, waiting chan struct{}
	delay           time.Duration
	rejected        atomic.Int64
}

func NewRequestGate(active, waiting int, delay time.Duration) *RequestGate {
	if active < 1 {
		active = 1
	}
	if waiting < 0 {
		waiting = 0
	}
	return &RequestGate{active: make(chan struct{}, active), waiting: make(chan struct{}, waiting), delay: delay}
}

func (g *RequestGate) Acquire(ctx context.Context) bool {
	select {
	case g.active <- struct{}{}:
		return true
	default:
	}
	select {
	case g.waiting <- struct{}{}:
		defer func() { <-g.waiting }()
	default:
		g.rejected.Add(1)
		return false
	}
	timer := time.NewTimer(g.delay)
	defer timer.Stop()
	select {
	case g.active <- struct{}{}:
		return true
	case <-ctx.Done():
	case <-timer.C:
	}
	g.rejected.Add(1)
	return false
}

func (g *RequestGate) Release() { <-g.active }

func (g *RequestGate) Active() int     { return len(g.active) }
func (g *RequestGate) Waiting() int    { return len(g.waiting) }
func (g *RequestGate) Rejected() int64 { return g.rejected.Load() }
