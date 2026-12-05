package worker

import (
	"sync"
	"sync/atomic"
	"time"
)

const (
	persistenceMinSamples  = 128
	persistenceWindow      = time.Second
	persistenceCooldown    = 5 * time.Second
	persistenceProbeLimit  = 10 * time.Second
	persistenceConfirm     = 3
	persistenceSparseLimit = 16
	persistenceRejectBase  = 15 * time.Second
	persistenceRejectMax   = 60 * time.Second
)

// Two bounded controllers per run: Apply/Complete and Advance. Decisions are
// based on completed transitions/s and end-to-end persistence latency, not
// SQL calls or a sum of overlapping database times. All probes submit new
// work exactly once; switching a route never retries an acknowledged or
// ambiguous commit. Old in-flight observations cannot enter a new epoch.
type persistenceController struct {
	apply, advance persistencePolicy
}

func newPersistenceController(batchApply bool) *persistenceController {
	c := &persistenceController{}
	c.apply.champion = batchApply
	if batchApply {
		c.apply.route.Store(1)
	}
	return c
}

type persistenceTicket struct {
	p        *persistencePolicy
	epoch    uint64
	start    time.Time
	pressure bool
}

func (c *persistenceController) admit(advance bool, now time.Time) persistenceTicket {
	p := &c.apply
	if advance {
		p = &c.advance
	}
	p.expireProbe(now)
	n := p.pending.Add(1)
	return persistenceTicket{p: p, epoch: p.route.Load(), start: now, pressure: n >= 2}
}
func (t persistenceTicket) batch() bool { return t.epoch&1 != 0 }
func (t persistenceTicket) finish(now time.Time, success, shutdown bool) {
	if t.p == nil {
		return
	}
	// A call can start alone and overlap a later admission before it
	// finishes. Count overlap observed at either boundary. Admission-only
	// sampling undercounts paired traffic and makes the 50% pressure gate
	// depend on which of the two completions lands at a window boundary.
	if t.p.pending.Add(-1) > 0 {
		t.pressure = true
	}
	if !shutdown {
		t.p.record(t, now, success)
	}
}

// The hot-path route snapshot and in-flight count are atomic. Only completion
// accounting takes a short per-operation lock; no lock spans database I/O,
// resource acquisition, channel operations, or application callbacks.
type persistencePolicy struct {
	route                    atomic.Uint64 // low bit = batch; remaining bits = policy generation
	pending                  atomic.Int64
	probeDeadline            atomic.Int64 // zero outside probes
	mu                       sync.Mutex
	champion, probing        bool
	stable                   int
	sparse                   int // consecutive completions without observed overlap
	rejections               int
	baseline                 persistenceScore
	window                   persistenceWindowStats
	cooldown, lastCompletion time.Time
}
type persistenceScore struct {
	rate, p95, p99, pressure float64
}
type persistenceWindowStats struct {
	start            time.Time
	count, pressured int
	buckets          [25]int
}

// Fixed buckets keep memory independent of the number of jobs. Percentiles
// are conservative bucket upper bounds, not exact measured percentiles.
var persistenceBounds = [24]time.Duration{
	25 * time.Microsecond, 50 * time.Microsecond, 100 * time.Microsecond, 200 * time.Microsecond,
	400 * time.Microsecond, 800 * time.Microsecond, time.Millisecond, 1500 * time.Microsecond,
	2 * time.Millisecond, 3 * time.Millisecond, 4 * time.Millisecond, 6 * time.Millisecond,
	8 * time.Millisecond, 12 * time.Millisecond, 16 * time.Millisecond, 25 * time.Millisecond,
	50 * time.Millisecond, 100 * time.Millisecond, 250 * time.Millisecond, 500 * time.Millisecond,
	time.Second, 2 * time.Second, 5 * time.Second, 20 * time.Second,
}

func (s *persistenceWindowStats) add(t persistenceTicket, now time.Time) {
	if s.start.IsZero() || t.start.Before(s.start) {
		s.start = t.start
	}
	s.count++
	if t.pressure {
		s.pressured++
	}
	elapsed := now.Sub(t.start)
	i := 0
	for i < len(persistenceBounds) && elapsed > persistenceBounds[i] {
		i++
	}
	s.buckets[i]++
}
func (s persistenceWindowStats) percentile(percent int) float64 {
	target := (s.count*percent + 99) / 100
	n := 0
	for i, v := range s.buckets {
		n += v
		if n >= target {
			if i == len(persistenceBounds) {
				return float64(24 * time.Hour)
			}
			return float64(persistenceBounds[i])
		}
	}
	return 0
}
func (s persistenceWindowStats) score(now time.Time) persistenceScore {
	return persistenceScore{rate: float64(s.count) / now.Sub(s.start).Seconds(),
		p95: s.percentile(95), p99: s.percentile(99), pressure: float64(s.pressured) / float64(s.count)}
}
func blendScore(a, b persistenceScore) persistenceScore {
	if a.rate == 0 {
		return b
	}
	return persistenceScore{rate: .8*a.rate + .2*b.rate, p95: .8*a.p95 + .2*b.p95,
		p99: .8*a.p99 + .2*b.p99, pressure: .8*a.pressure + .2*b.pressure}
}
func (p *persistencePolicy) publish(batch bool) {
	epoch := (p.route.Load() &^ uint64(1)) + 2
	if batch {
		epoch |= 1
	}
	p.route.Store(epoch)
	p.window = persistenceWindowStats{}
	p.stable = 0
}
func (p *persistencePolicy) settle(batch bool, now time.Time) {
	p.champion, p.probing = batch, false
	p.probeDeadline.Store(0)
	p.baseline = persistenceScore{}
	p.sparse = 0
	p.cooldown = now.Add(persistenceCooldown)
	p.publish(batch)
}

// A rejected probe is evidence, not a timer for trying the same thing
// every few seconds. Back off exponentially under unchanged demand.
func (p *persistencePolicy) reject(now time.Time) {
	p.rejections = min(p.rejections+1, 3)
	p.settle(p.champion, now)
	p.cooldown = now.Add(min(persistenceRejectMax, persistenceRejectBase<<uint(p.rejections-1)))
}

// A genuine load-regime change invalidates old comparisons. Return to the
// low-latency route even before a full measurement window completes.
func (p *persistencePolicy) lowDemand(now time.Time) {
	p.rejections = 0
	p.settle(false, now)
}

// During a Batch probe use a full-size bounded collection window as the
// candidate. The dispatcher resumes capacity tuning after the probe.
// Read only atomics; transient races can affect one collection, never fences.
func (c *persistenceController) batchProbe() bool {
	return (c.apply.probeDeadline.Load() != 0 && c.apply.route.Load()&1 != 0) ||
		(c.advance.probeDeadline.Load() != 0 && c.advance.route.Load()&1 != 0)
}

// No periodic goroutine is needed. The first admission/completion after
// an expired probe returns future calls to the champion, including after idle.
func (p *persistencePolicy) expireProbe(now time.Time) {
	deadline := p.probeDeadline.Load()
	if deadline == 0 || now.UnixNano() < deadline {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if deadline = p.probeDeadline.Load(); deadline != 0 && now.UnixNano() >= deadline {
		p.reject(now)
	}
}
func (p *persistencePolicy) record(t persistenceTicket, now time.Time, success bool) {
	p.expireProbe(now)
	if p.route.Load() != t.epoch {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.route.Load() != t.epoch {
		return
	}
	if !success {
		// Do not reissue the failed write. Prefer future direct writes after
		// an observed batch failure; direct-probe failure returns to champion.
		if t.batch() {
			// An actual write failure is stronger than a slow probe.
			p.champion = false
			p.reject(now)
		} else if p.probing {
			p.reject(now)
		} else {
			p.baseline = persistenceScore{}
			p.cooldown = now.Add(persistenceCooldown)
			p.publish(false)
		}
		return
	}
	if !p.lastCompletion.IsZero() && now.Sub(p.lastCompletion) > 2*persistenceWindow {
		p.lowDemand(now)
		p.lastCompletion = now
		return
	}
	if now.After(p.lastCompletion) {
		p.lastCompletion = now
	}
	if t.pressure {
		p.sparse = 0
	} else {
		p.sparse++
	}
	if p.sparse >= persistenceSparseLimit {
		// Reset once per sparse streak, not on every isolated completion.
		if p.champion || p.probing || p.rejections > 0 || p.stable > 0 {
			p.lowDemand(now)
			return
		}
		p.sparse = persistenceSparseLimit
	}
	p.window.add(t, now)
	if p.window.count < persistenceMinSamples || now.Sub(p.window.start) < persistenceWindow {
		return
	}
	score := p.window.score(now)
	p.window = persistenceWindowStats{}
	p.evaluate(score, now)
}
func (p *persistencePolicy) evaluate(score persistenceScore, now time.Time) {
	// A sparse workload cannot establish a throughput advantage. Do not
	// compare windows with inadequate parallel demand.
	if score.pressure < .5 {
		if p.probing || p.champion || p.rejections > 0 {
			p.lowDemand(now)
		} else {
			p.stable = 0
			p.baseline = persistenceScore{}
		}
		return
	}
	if now.Before(p.cooldown) {
		return
	}
	if !p.probing {
		p.baseline = blendScore(p.baseline, score)
		p.stable++
		if p.stable >= persistenceConfirm {
			p.probing = true
			p.probeDeadline.Store(now.Add(persistenceProbeLimit).UnixNano())
			p.publish(!p.champion)
		}
		return
	}
	base := p.baseline
	if base.rate <= 0 {
		p.reject(now)
		return
	}
	batchCandidate := !p.champion
	// A batch must earn its queueing cost through a material completion
	// rate gain, while preserving the tail-latency guardrail. Direct can
	// also win with similar throughput and substantially lower latency.
	tailOK := score.p95 <= 1.25*base.p95 && score.p99 <= 1.5*base.p99
	better := score.rate >= 1.15*base.rate && tailOK
	if !batchCandidate {
		better = better || (score.rate >= .95*base.rate && score.p95 <= .85*base.p95 && score.p99 <= base.p99)
	}
	if !better {
		p.reject(now)
		return
	}
	p.stable++
	if p.stable >= persistenceConfirm {
		p.rejections = 0
		p.settle(batchCandidate, now)
	}
}
