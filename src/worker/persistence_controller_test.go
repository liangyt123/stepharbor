package worker

import (
	"testing"
	"time"
)

func goodScore(rate, p95, p99 float64) persistenceScore {
	return persistenceScore{rate: rate, p95: p95, p99: p99, pressure: .9}
}
func TestPersistenceControllerStableProbeAndRollback(t *testing.T) {
	c := newPersistenceController(false)
	p := &c.advance
	now := time.Unix(1, 0)
	base := goodScore(1000, 1000, 2000)
	for i := 0; i < 3; i++ {
		now = now.Add(time.Second)
		p.evaluate(base, now)
	}
	if !p.probing || p.route.Load()&1 == 0 {
		t.Fatal("batch probe did not start")
	}
	// Bad tail rejects immediately, with no changes to Apply's route.
	now = now.Add(time.Second)
	p.evaluate(goodScore(1400, 4000, 5000), now)
	if p.probing || p.route.Load()&1 != 0 || c.apply.route.Load() != 0 {
		t.Fatal("tail guard failed")
	}
	for i := 0; i < 3; i++ {
		now = now.Add(time.Second)
		p.evaluate(base, now)
	}
	if p.probing {
		t.Fatal("cooldown ignored")
	}
	now = now.Add(persistenceRejectBase)
	for i := 0; i < 3; i++ {
		now = now.Add(time.Second)
		p.evaluate(base, now)
	}
	for i := 0; i < 3; i++ {
		now = now.Add(time.Second)
		p.evaluate(goodScore(1200, 1100, 2200), now)
	}
	if p.probing || !p.champion || p.route.Load()&1 == 0 {
		t.Fatal("stable gain not accepted")
	}
	// With similar throughput, substantially faster direct can win back.
	now = now.Add(6 * time.Second)
	for i := 0; i < 3; i++ {
		now = now.Add(time.Second)
		p.evaluate(goodScore(1200, 2000, 3000), now)
	}
	for i := 0; i < 3; i++ {
		now = now.Add(time.Second)
		p.evaluate(goodScore(1180, 1500, 2000), now)
	}
	if p.champion || p.route.Load()&1 != 0 {
		t.Fatal("direct did not recover")
	}
}
func TestPersistenceControllerEpochsPressureAndFailure(t *testing.T) {
	c := newPersistenceController(true)
	now := time.Unix(100, 0)
	a := c.admit(false, now)
	b := c.admit(false, now)
	if !a.batch() || a.pressure || !b.pressure {
		t.Fatal("admission state")
	}
	a.finish(now.Add(time.Millisecond), false, false)
	if c.apply.route.Load()&1 != 0 {
		t.Fatal("batch failure should select direct for future work")
	}
	b.finish(now.Add(2*time.Millisecond), true, false)
	if c.apply.window.count != 0 || c.apply.pending.Load() != 0 {
		t.Fatal("stale observation or pending leak")
	}
	p := &c.advance
	for i := 0; i < 10; i++ {
		p.evaluate(persistenceScore{rate: 1000, p95: 100, p99: 200, pressure: .1}, now)
	}
	if p.probing || p.route.Load() != 0 {
		t.Fatal("sparse load must not probe")
	}
}
func TestPersistenceControllerRealWindows(t *testing.T) {
	c := newPersistenceController(false)
	now := time.Unix(100, 0)
	for window := 0; window < 3; window++ {
		for i := 0; i < 256; i++ {
			a := c.admit(true, now)
			b := c.admit(true, now)
			a.finish(now.Add(time.Millisecond), true, false)
			b.finish(now.Add(time.Millisecond), true, false)
			now = now.Add(5 * time.Millisecond)
		}
	}
	if !c.advance.probing || c.advance.route.Load()&1 == 0 {
		t.Fatalf("completed windows did not trigger probe: stable=%d pressure=%d/%d", c.advance.stable, c.advance.window.pressured, c.advance.window.count)
	}
}

func TestPersistenceProbeExpiresWithoutCompletions(t *testing.T) {
	c := newPersistenceController(false)
	p := &c.advance
	now := time.Unix(100, 0)
	for i := 0; i < 3; i++ {
		now = now.Add(time.Second)
		p.evaluate(goodScore(1000, 1000, 2000), now)
	}
	stalled := c.admit(true, now)
	if !stalled.batch() {
		t.Fatal("expected candidate")
	}
	later := now.Add(persistenceProbeLimit)
	next := c.admit(true, later)
	if next.batch() || p.probing {
		t.Fatal("expired probe still admitting batch")
	}
	stalled.finish(later, true, false)
	next.finish(later.Add(time.Millisecond), true, false)
	if p.pending.Load() != 0 || p.window.count != 1 {
		t.Fatal("expired epoch was counted or leaked")
	}
}

func TestPersistencePressureCountsOverlapAtEitherBoundary(t *testing.T) {
	c := newPersistenceController(false)
	now := time.Unix(100, 0)
	a := c.admit(false, now)
	b := c.admit(false, now.Add(time.Microsecond))
	if a.pressure || !b.pressure {
		t.Fatal("unexpected admission pressure")
	}
	a.finish(now.Add(time.Millisecond), true, false)
	b.finish(now.Add(2*time.Millisecond), true, false)
	if c.apply.window.count != 2 || c.apply.window.pressured != 2 || c.apply.pending.Load() != 0 {
		t.Fatalf("paired overlap undercounted: %+v", c.apply.window)
	}
	solo := c.admit(false, now.Add(3*time.Millisecond))
	solo.finish(now.Add(4*time.Millisecond), true, false)
	if c.apply.window.count != 3 || c.apply.window.pressured != 2 {
		t.Fatalf("isolated call incorrectly counted as pressure: %+v", c.apply.window)
	}
}

func TestPersistenceControllerSerialTrafficDoesNotProbe(t *testing.T) {
	c := newPersistenceController(false)
	now := time.Unix(100, 0)
	for i := 0; i < 1200; i++ {
		ticket := c.admit(true, now)
		ticket.finish(now.Add(time.Millisecond), true, false)
		now = now.Add(5 * time.Millisecond)
	}
	if c.advance.probing || c.advance.route.Load() != 0 || c.advance.stable != 0 {
		t.Fatal("serial traffic must not trigger a probe")
	}
}

func TestPersistenceRejectedProbeBackoffAndRegimeChange(t *testing.T) {
	c := newPersistenceController(false)
	p := &c.advance
	now := time.Unix(100, 0)
	base := goodScore(1000, 1000, 2000)
	for attempt := 0; attempt < 3; attempt++ {
		for range persistenceConfirm {
			now = now.Add(time.Second)
			p.evaluate(base, now)
		}
		if !p.probing || !c.batchProbe() {
			t.Fatal("probe did not start")
		}
		now = now.Add(time.Second)
		p.evaluate(goodScore(800, 1000, 2000), now)
		want := min(persistenceRejectMax, persistenceRejectBase<<uint(attempt))
		if p.probing || p.cooldown.Sub(now) != want || c.batchProbe() {
			t.Fatalf("rejection %d cooldown=%v", attempt, p.cooldown.Sub(now))
		}
		for range 6 {
			now = now.Add(time.Second)
			p.evaluate(base, now)
		}
		if p.probing {
			t.Fatal("repeated rejected probe too soon")
		}
		now = p.cooldown
	}
	p.evaluate(persistenceScore{rate: 100, p95: 100, p99: 200, pressure: 0}, now)
	if p.rejections != 0 || p.champion || p.probing {
		t.Fatal("new demand regime retained stale decision")
	}
}

func TestPersistenceBatchReturnsToDirectBeforeFullWindow(t *testing.T) {
	c := newPersistenceController(true)
	now := time.Unix(100, 0)
	for range persistenceSparseLimit {
		ticket := c.admit(false, now)
		if !ticket.batch() {
			t.Fatal("premature switch")
		}
		ticket.finish(now.Add(time.Millisecond), true, false)
		now = now.Add(2 * time.Millisecond)
	}
	next := c.admit(false, now)
	if next.batch() || c.apply.champion {
		t.Fatal("sparse workload retained Batch")
	}
	next.finish(now.Add(time.Millisecond), true, false)
}
