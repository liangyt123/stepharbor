package admission

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/scheduler"
)

func TestFeedbackAndErrorPreservation(t *testing.T) {
	resources := scheduler.NewResources(scheduler.ResourceConfig{NetworkSlots: 2})
	busy := errors.New("overloaded")
	c, err := New(resources, Config{Total: 2, Lanes: map[string]int{"a": 1, "b": 1}, MaxPause: time.Second,
		Overload: func(err error) time.Duration {
			if errors.Is(err, busy) {
				return time.Hour
			}
			return 0
		}})
	if err != nil {
		t.Fatal(err)
	}
	policy, err := c.Policy("a")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	err = policy(context.Background(), func(context.Context) error {
		calls++
		return busy
	})
	if !errors.Is(err, busy) || calls != 1 || c.Snapshot("a").Backpressure != 1 || c.Snapshot("a").InFlight != 0 {
		t.Fatalf("calls=%d err=%v snapshot=%+v", calls, err, c.Snapshot("a"))
	}
	other, err := c.Policy("b")
	if err != nil {
		t.Fatal(err)
	}
	if err := other(context.Background(), func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := policy(ctx, func(context.Context) error {
		t.Fatal("executed canceled request")
		return nil
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
	if _, err := c.Policy("unknown"); !errors.Is(err, scheduler.ErrUnknownLane) {
		t.Fatalf("err=%v", err)
	}
}

func TestInvalidCapacity(t *testing.T) {
	r := scheduler.NewResources(scheduler.ResourceConfig{NetworkSlots: 2})
	for _, cfg := range []Config{
		{Total: 3, Lanes: map[string]int{"a": 1}},
		{Total: 2, Lanes: map[string]int{"a": 2, "b": 1}},
		{Total: 2, Lanes: map[string]int{"": 1}},
	} {
		if _, err := New(r, cfg); err == nil {
			t.Fatalf("accepted %+v", cfg)
		}
	}
}
