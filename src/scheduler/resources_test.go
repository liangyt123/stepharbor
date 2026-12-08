package scheduler

import (
	"context"
	"errors"
	"testing"
)

func TestScopeRejectsNestedPark(t *testing.T) {
	for _, sharded := range []bool{false, true} {
		r := NewResources(ResourceConfig{CPUSlots: 1, ShardedCPU: sharded})
		scope, ok := r.Enter(context.Background())
		if !ok {
			t.Fatal("enter failed")
		}
		err := scope.Park(PhaseOther, func() error {
			if r.Stats().CPUUsed != 0 {
				t.Fatal("CPU not parked")
			}
			return scope.Park(PhaseBatch, func() error {
				t.Fatal("nested callback ran")
				return nil
			})
		})
		if !errors.Is(err, ErrScopeState) || r.Stats().CPUUsed != 1 {
			t.Fatalf("nested park: %v", err)
		}
		scope.Leave()
		scope.Leave()
		if r.Stats().CPUUsed != 0 {
			t.Fatal("CPU leaked")
		}
		if err := scope.Park(PhaseOther, func() error { return nil }); !errors.Is(err, ErrScopeState) {
			t.Fatalf("closed scope: %v", err)
		}
	}
}

func TestScopeCanceledResumeDoesNotWaitForCPU(t *testing.T) {
	for _, sharded := range []bool{false, true} {
		r := NewResources(ResourceConfig{CPUSlots: 1, ShardedCPU: sharded})
		ctx, cancel := context.WithCancel(context.Background())
		scope, ok := r.Enter(ctx)
		if !ok {
			cancel()
			t.Fatal("enter failed")
		}
		var blocker *Scope
		err := scope.Park(PhaseOther, func() error {
			blocker, ok = r.Enter(context.Background())
			if !ok {
				t.Fatal("blocker enter failed")
			}
			cancel()
			return nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("resume after cancellation: %v", err)
		}
		scope.Leave()
		if r.Stats().CPUUsed != 1 {
			t.Fatal("canceled scope released another owner's permit")
		}
		blocker.Leave()
		for _, phase := range r.Stats().Phases {
			if phase.Current != 0 {
				t.Fatalf("phase leaked: %+v", phase)
			}
		}
	}
}

func TestRunReservedReturnsLivePermit(t *testing.T) {
	r := NewResources(ResourceConfig{CPUSlots: 1})
	if !r.TryReserve() {
		t.Fatal("reserve failed")
	}
	if !r.RunReserved(context.Background(), func(ctx context.Context) {
		if ScopeFrom(ctx) == nil || r.Stats().CPUUsed != 1 || r.Stats().LiveUsed != 1 {
			t.Fatal("missing execution permits")
		}
	}) {
		t.Fatal("reserved execution did not start")
	}
	if r.Stats().CPUUsed != 0 || r.Stats().LiveUsed != 0 {
		t.Fatal("execution permits leaked")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if !r.TryReserve() {
		t.Fatal("reserve failed")
	}
	if r.RunReserved(ctx, func(context.Context) {
		t.Fatal("canceled execution started")
	}) {
		t.Fatal("canceled execution reported start")
	}
	if r.Stats().LiveUsed != 0 || r.Stats().CPUUsed != 0 {
		t.Fatal("canceled execution leaked permits")
	}
}

func TestClaimReservedTransfersOnlyReturnedCapacity(t *testing.T) {
	r := NewResources(ResourceConfig{CPUSlots: 1, NetworkSlots: 3})
	ctx := context.Background()
	items, err := ClaimReserved(ctx, r, 4, func(expand func() int) ([]int, error) {
		if r.Stats().LiveUsed != 1 || expand() != 4 {
			t.Fatal("unexpected claim budget")
		}
		return []int{1, 2}, nil
	})
	if err != nil || len(items) != 2 || r.Stats().LiveUsed != 2 {
		t.Fatalf("claim: %v %v live=%d", items, err, r.Stats().LiveUsed)
	}
	for range items {
		r.RunReserved(ctx, func(context.Context) {})
	}
	failure := errors.New("claim failed")
	_, err = ClaimReserved(ctx, r, 4, func(expand func() int) ([]int, error) {
		expand()
		return nil, failure
	})
	if !errors.Is(err, failure) || r.Stats().LiveUsed != 0 {
		t.Fatalf("failed claim leaked capacity: %v", err)
	}
	_, err = ClaimReserved(ctx, r, 1, func(func() int) ([]int, error) {
		return []int{1, 2}, nil
	})
	if err == nil || r.Stats().LiveUsed != 0 {
		t.Fatal("over-budget claim was accepted or leaked permits")
	}
}

func TestIndependentLiveSlots(t *testing.T) {
	r := NewResources(ResourceConfig{CPUSlots: 2, NetworkSlots: 3, LiveSlots: 8})
	stats := r.Stats()
	if stats.LiveLimit != 8 || stats.NetworkLimit != 3 || stats.CPULimit != 2 {
		t.Fatalf("unexpected independent capacities: %+v", stats)
	}
	for i := 0; i < 8; i++ {
		if !r.TryReserve() {
			t.Fatal("live capacity prematurely exhausted")
		}
	}
	if r.TryReserve() {
		t.Fatal("live capacity exceeded")
	}
	for i := 0; i < 8; i++ {
		r.Release()
	}
}

func TestComputeOnlyReservedScope(t *testing.T) {
	r := NewResources(ResourceConfig{CPUSlots: 1, LiveSlots: 1, ComputeOnly: true})
	ctx := context.Background()
	if !r.Reserve(ctx) {
		t.Fatal("reserve failed")
	}
	r.RunReserved(ctx, func(ctx context.Context) {
		if ScopeFrom(ctx) != nil || r.Stats().CPUUsed != 0 || r.Stats().LiveUsed != 1 {
			t.Fatal("unexpected job-wide CPU permit")
		}
		if err := r.Compute(ctx, func() {
			if r.Stats().CPUUsed != 1 {
				t.Fatal("compute permit missing")
			}
		}); err != nil {
			t.Fatal(err)
		}
		if r.Stats().CPUUsed != 0 {
			t.Fatal("compute permit leaked")
		}
	})
	if r.Stats().LiveUsed != 0 {
		t.Fatal("live permit leaked")
	}
}
