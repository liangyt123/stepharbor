package worker

import (
	"testing"
	"time"
)

func capacityWindow(p *batchCapacity, items, groups int, cost, latency time.Duration) {
	for range batchCapacityWindow {
		p.observe(batchCapacitySample{items: items, groups: groups, capacity: p.current,
			service: cost * time.Duration(items), elapsed: latency * time.Duration(items)})
	}
}

func TestAutoCapacityGrowsAndRemainsBounded(t *testing.T) {
	p := newBatchCapacity(8, 500*time.Microsecond)
	if p.current != 4 {
		t.Fatal(p.current)
	}
	if p.wait(time.Second, 1) != 0 {
		t.Fatal("idle singleton delayed")
	}
	for range 20 {
		capacityWindow(&p, p.current, 1, time.Millisecond, 2*time.Millisecond)
	}
	if p.current != 8 || p.delay != 25*time.Microsecond {
		t.Fatalf("capacity=%d delay=%s", p.current, p.delay)
	}
	if p.wait(0, 8) != 0 {
		t.Fatal("full batch delayed")
	}
}

func TestAutoCapacityShrinksOnCostAndSparseLoad(t *testing.T) {
	p := newBatchCapacity(16, 500*time.Microsecond)
	for range 4 {
		capacityWindow(&p, p.current, 1, time.Millisecond, 2*time.Millisecond)
	}
	if p.current != 8 {
		t.Fatal(p.current)
	}
	capacityWindow(&p, p.current, 1, 2*time.Millisecond, 5*time.Millisecond)
	if p.current != 4 {
		t.Fatalf("regression did not halve capacity: %d", p.current)
	}
	capacityWindow(&p, 4, 1, time.Millisecond, 2*time.Millisecond)
	capacityWindow(&p, 4, 1, time.Millisecond, 2*time.Millisecond)
	if p.current != 4 {
		t.Fatal("cooldown ignored")
	}
	capacityWindow(&p, 4, 1, time.Millisecond, 2*time.Millisecond)
	if p.current != 5 {
		t.Fatal("growth did not resume")
	}
	for range 8 {
		capacityWindow(&p, 1, 1, time.Millisecond, 2*time.Millisecond)
	}
	if p.current != 2 {
		t.Fatal("sparse load did not shrink to minimum")
	}
}

func TestAutoCapacityErrorAndMixedDispatches(t *testing.T) {
	p := newBatchCapacity(8, 500*time.Microsecond)
	for range 8 {
		capacityWindow(&p, p.current, 2, time.Millisecond, 2*time.Millisecond)
	}
	if p.current != 4 {
		t.Fatalf("mixed collection incorrectly treated as full: %d", p.current)
	}
	p.observe(batchCapacitySample{failed: true})
	if p.current != 2 || p.samples != 0 {
		t.Fatal("failed write did not reduce future capacity")
	}
	one := newBatchCapacity(1, 0)
	one.observe(batchCapacitySample{failed: true})
	if one.current != 1 || one.wait(time.Second, 1) != 0 {
		t.Fatal("single-capacity bounds")
	}
}
