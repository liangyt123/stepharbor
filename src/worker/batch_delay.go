package worker

import "time"

// batchDelay is owned by the single dispatcher. It is intentionally bounded
// by ApplyDelay, not a throughput controller for database concurrency.
type batchDelay struct {
	maximum, minimum, current time.Duration
}

func newBatchDelay(maximum time.Duration) batchDelay {
	return batchDelay{maximum: maximum, minimum: min(maximum, 25*time.Microsecond), current: maximum}
}
func (p *batchDelay) wait(idle time.Duration, queued int) time.Duration {
	// An isolated submission after a quiet period should not pay a
	// coalescing delay. Already queued work still shares one dispatch.
	if queued == 1 && idle > max(4*p.maximum, 2*time.Millisecond) {
		return 0
	}
	return p.current
}
func (p *batchDelay) observe(size, capacity int) {
	if size <= 1 {
		p.current = max(p.minimum, p.current/2)
		return
	}
	// Restore the full configured window under well-filled batches.
	if size*2 >= capacity {
		p.current = min(p.maximum, max(p.minimum, p.current*2))
	}
}
