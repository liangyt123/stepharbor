package scheduler

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestResourceIOContract(t *testing.T) {
	for _, sharded := range []bool{false, true} {
		r := NewResources(ResourceConfig{CPUSlots: 1, NetworkSlots: 1, DatabaseSlots: 1, LiveSlots: 1, ShardedCPU: sharded})
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		cause := errors.New("io failed")
		if !r.Reserve(ctx) {
			t.Fatal("reserve failed")
		}
		r.RunReserved(ctx, func(ctx context.Context) {
			scope := ScopeFrom(ctx)
			if scope == nil {
				t.Fatal("missing scope")
			}
			for _, io := range []struct {
				run   func(context.Context, func() error) error
				phase Phase
			}{{scope.Network, PhaseModel}, {scope.Database, PhaseDatabase}} {
				err := io.run(ctx, func() error {
					stats := r.Stats()
					if stats.CPUUsed != 0 || stats.LiveUsed != 1 {
						t.Fatalf("incorrect parked permits: %+v", stats)
					}
					for _, phase := range stats.Phases {
						if phase.Phase == io.phase && phase.Current != 1 {
							t.Fatal("missing phase accounting")
						}
					}
					return cause
				})
				if !errors.Is(err, cause) || r.Stats().CPUUsed != 1 {
					t.Fatalf("io resume: %v", err)
				}
			}
		})
		stats := r.Stats()
		if stats.CPUUsed != 0 || stats.LiveUsed != 0 || stats.NetworkUsed != 0 || stats.DatabaseUsed != 0 {
			t.Fatalf("permit leaked: %+v", stats)
		}
		for _, phase := range stats.Phases {
			if phase.Current != 0 {
				t.Fatal(phase)
			}
		}
	}
}

func TestResourceCanceledAdmissionContract(t *testing.T) {
	r := NewResources(ResourceConfig{CPUSlots: 1, NetworkSlots: 1, DatabaseSlots: 1, LiveSlots: 1})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r.Reserve(ctx) {
		t.Fatal("canceled live reservation accepted")
	}
	for _, run := range []func(context.Context, func() error) error{r.Network, r.Database} {
		err := run(ctx, func() error {
			t.Fatal("canceled callback executed")
			return nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
	stats := r.Stats()
	if stats.LiveUsed != 0 || stats.NetworkUsed != 0 || stats.DatabaseUsed != 0 {
		t.Fatal(stats)
	}
}

func TestResourcePanicReleaseContract(t *testing.T) {
	r := NewResources(ResourceConfig{CPUSlots: 1, NetworkSlots: 1, DatabaseSlots: 1, LiveSlots: 1})
	ctx := context.Background()
	for _, run := range []func(context.Context, func() error) error{r.Network, r.Database} {
		func() {
			defer func() {
				if recover() != "failure" {
					t.Error("panic not propagated")
				}
			}()
			_ = run(ctx, func() error { panic("failure") })
		}()
	}
	stats := r.Stats()
	if stats.NetworkUsed != 0 || stats.DatabaseUsed != 0 {
		t.Fatal(stats)
	}
}
