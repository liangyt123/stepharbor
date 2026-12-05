package worker

import "time"

const batchCapacityWindow = 8

// Auto's dispatcher owns one bounded collection policy. Route selection
// measures the resulting end-to-end behavior separately for Apply and Advance.
// Capacity is a collection limit, not a change to database concurrency or the
// adapter's transaction-size/byte limits. Fixed profiles never use this policy.
type batchCapacity struct {
	maximum, current                 int
	maxDelay, minDelay, delay        time.Duration
	windowsToGrow                    int
	samples, items, groups, capacity int
	service, elapsed                 time.Duration
	full                             int
	lastCost, lastLatency            time.Duration
}

type batchCapacitySample struct {
	items, groups, capacity int
	service                 time.Duration // sum of adapter dispatch durations
	elapsed                 time.Duration // sum of per-item enqueue-to-ack durations
	failed                  bool
}

func newBatchCapacity(maximum int, maxDelay time.Duration) batchCapacity {
	return batchCapacity{
		maximum: maximum, current: min(4, maximum),
		maxDelay: maxDelay, minDelay: min(maxDelay, 25*time.Microsecond),
		delay: min(maxDelay, 100*time.Microsecond),
	}
}

func (p *batchCapacity) wait(idle time.Duration, queued int) time.Duration {
	if queued >= p.current || (queued == 1 && idle > max(4*p.maxDelay, 2*time.Millisecond)) {
		return 0
	}
	return p.delay
}

func (p *batchCapacity) resetWindow() {
	p.samples, p.items, p.groups, p.capacity, p.full = 0, 0, 0, 0, 0
	p.service, p.elapsed = 0, 0
}

func (p *batchCapacity) decrease() {
	p.current = max(min(2, p.maximum), p.current/2)
	p.delay = max(p.minDelay, p.delay/2)
	p.windowsToGrow = 2
	p.lastCost, p.lastLatency = 0, 0
	p.resetWindow()
}

func (p *batchCapacity) observe(s batchCapacitySample) {
	// Errors do not cause replay. Only future collection sizes are reduced.
	if s.failed {
		p.decrease()
		return
	}
	if s.items <= 0 || s.groups <= 0 || s.capacity <= 0 {
		return
	}
	p.samples++
	p.items += s.items
	p.groups += s.groups
	p.capacity += s.capacity
	p.service += s.service
	p.elapsed += s.elapsed
	if s.items == s.capacity && s.groups == 1 {
		p.full++
	}
	if p.samples < batchCapacityWindow {
		return
	}

	cost := p.service / time.Duration(p.items)
	latency := p.elapsed / time.Duration(p.items)
	// Compare consecutive bounded windows. A larger batch must not cause
	// disproportionate latency or raise resource cost. These are local
	// proxies: the outer controller still evaluates actual completion rate
	// and tail latency before adopting Batch as its route.
	regression := p.lastCost > 0 && p.lastLatency > 0 &&
		(latency > 2*p.lastLatency ||
			(latency > p.lastLatency+p.lastLatency/2 && cost >= p.lastCost-p.lastCost/20) ||
			(cost > p.lastCost+p.lastCost/4 && latency >= p.lastLatency))
	sparse := p.items*2 < p.capacity || p.items < 2*p.groups
	if regression || sparse {
		p.decrease()
		return
	}

	// Do not confuse a mixed Apply/Advance collection with a full
	// physical batch. Grow only when actual dispatches are homogeneous
	// and at least half the sampled collections reached the limit.
	filled := p.items*4 >= p.capacity*3 && p.full*2 >= p.samples
	if p.windowsToGrow > 0 {
		p.windowsToGrow--
	} else if filled {
		p.current = min(p.maximum, p.current+1)
	}
	// With enough queued work, a larger capacity does not need a longer
	// artificial wait. Moderate fill may benefit from a small extra wait,
	// but only while measured cost and latency are not worsening.
	if filled {
		p.delay = max(p.minDelay, p.delay/2)
	} else if p.lastCost > 0 && cost <= p.lastCost && latency <= p.lastLatency {
		p.delay = min(p.maxDelay, p.delay+p.minDelay)
	}
	p.lastCost, p.lastLatency = cost, latency
	p.resetWindow()
}

// Adopt the tested full-size candidate before attempting local tuning.
func (p *batchCapacity) startFull() {
	p.current, p.delay = p.maximum, p.maxDelay
	p.windowsToGrow = 0
	p.lastCost, p.lastLatency = 0, 0
	p.resetWindow()
}
