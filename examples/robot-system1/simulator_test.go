package main

import (
	"bytes"
	"context"
	"errors"
	"go/build"
	"math"
	"testing"
)

func TestPrioritiesAndRestartHysteresis(t *testing.T) {
	for _, bad := range []observation{
		{false, 5, 8}, {true, 4, 8}, {true, 6, 8}, {true, 5, -1}, {true, 5, 9}, {true, 5, 0}, {true, 5, 1},
	} {
		c := controller{}
		for tick, want := range []int{0, 2, 2, 2, 2, 0, 0, 1, 2} {
			o := observation{true, tick, 8}
			switch tick {
			case 5:
				o = bad
			case 7:
				o.clearance = 4
			}
			if got := c.step(tick, o); got != want {
				t.Fatalf("obs=%+v tick=%d got=%d want=%d", bad, tick, got, want)
			}
		}
	}
}

func TestGateAndMissionSweep(t *testing.T) {
	for seed := uint32(0); seed < 60; seed++ {
		r, err := evaluate(context.Background(), seed)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		for _, c := range r.Cases {
			switch c.Name {
			case clearLane:
				if c.Policy.Ticks != 13 || c.Policy.Stops != 1 {
					t.Fatalf("unexpected clear run: %+v", c.Policy)
				}
			case shutter:
				if !c.Policy.Done || c.Policy.Ticks <= 13 || c.Policy.Collisions != 0 || c.Cruise.Collisions != 1 {
					t.Fatalf("gate seed=%d: %+v", seed, c)
				}
			case dropouts:
				if c.Policy.Stops < 10 || c.Cruise.BlindMoves == 0 || !c.Policy.Done {
					t.Fatalf("dropout seed=%d: %+v", seed, c)
				}
			case permanent:
				if c.Policy.Position != 6 || c.Policy.Ticks != 40 || c.Policy.BlindMoves != 0 || c.Policy.Done {
					t.Fatalf("fault: %+v", c)
				}
			}
		}
	}
}

func TestReplayAndVerifier(t *testing.T) {
	r, err := evaluate(context.Background(), math.MaxUint32)
	if err != nil {
		t.Fatal(err)
	}
	again, err := evaluate(context.Background(), r.Seed)
	if err != nil {
		t.Fatal(err)
	}
	var a, b bytes.Buffer
	printReport(&a, r)
	printReport(&b, again)
	if a.String() != b.String() {
		t.Fatal("rendered report changed for the same seed")
	}
	r.Cases[0].Policy.Trace = "tampered"
	if _, err := verify(context.Background(), r); err == nil {
		t.Fatal("accepted altered trace")
	}
	if _, err := verify(context.Background(), report{}); err == nil {
		t.Fatal("accepted missing results")
	}
}

func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := evaluate(ctx, 7); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
}

func BenchmarkPolicyTick(b *testing.B) {
	c := controller{}
	o := observation{true, 0, horizon}
	b.ReportAllocs()
	var sum int
	for n := 0; n < b.N; n++ {
		o.stamp = n
		o.clearance = n % 9
		sum += c.step(n, o)
	}
	if b.N > 20 && sum == 0 {
		b.Fatal("no activity")
	}
}

func TestClockDoesNotRearmWithRepeatedOrSkippedTicks(t *testing.T) {
	c := controller{}
	// Re-sent samples cannot advance arming; moving backwards cannot reset the clock.
	for _, x := range []struct{ tick, stamp, want int }{
		{1, 1, 0}, {1, 1, 0}, {0, 0, 0}, {2, 2, 0}, {3, 3, 2}, {5, 5, 0}, {6, 6, 2},
		{7, 6, 0}, {8, 8, 0}, {9, 9, 2}, {10, 11, 0},
	} {
		if got := c.step(x.tick, observation{true, x.stamp, 8}); got != x.want {
			t.Fatalf("tick=%d stamp=%d got=%d want=%d", x.tick, x.stamp, got, x.want)
		}
	}
}
func TestUnsupportedWorldOrAction(t *testing.T) {
	ctx := context.Background()
	for _, x := range []struct {
		scene scenario
		move  int
	}{{"typo", 0}, {clearLane, -1}, {clearLane, 3}} {
		if _, err := runWorld(ctx, x.scene, 0, func(int, observation) int { return x.move }); err == nil {
			t.Fatalf("accepted %+v", x)
		}
	}
}

func TestCompoundMissionExposesBothHazards(t *testing.T) {
	for seed := uint32(0); seed < 60; seed++ {
		base := controller{}
		guarded, err := runWorld(context.Background(), "two-gate-recovery", seed, func(t int, o observation) int { return min(1, base.step(t, o)) })
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		reflex := controller{}
		adapt, err := runWorld(context.Background(), "two-gate-recovery", seed, reflex.step)
		if err != nil {
			t.Fatal(err)
		}
		blind, err := runWorld(context.Background(), "two-gate-recovery", seed, func(int, observation) int { return 2 })
		if err != nil {
			t.Fatal(err)
		}
		for _, safe := range []result{guarded, adapt} {
			if !safe.Done || safe.Position != 48 || safe.Collisions != 0 || safe.BlindMoves != 0 {
				t.Fatalf("seed %d failed compound mission: %+v", seed, safe)
			}
		}
		if blind.Collisions != 2 || blind.BlindMoves == 0 || adapt.Ticks >= guarded.Ticks {
			t.Fatalf("seed %d: adaptive=%+v cautious=%+v blind=%+v", seed, adapt, guarded, blind)
		}
	}
}

// The fast loop's example has no hardware or model adapter. Keep this list to
// direct production imports; standard test packages and framework internals are
// intentionally out of scope. New integrations must explicitly revisit the demo.
func TestDirectImportsStayOffline(t *testing.T) {
	p, err := build.Default.ImportDir(".", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range p.Imports {
		switch path {
		case "context", "crypto/sha256", "encoding/hex", "flag", "fmt", "io", "os",
			"github.com/liangyt123/stepharbor/plugins/codec/record",
			"github.com/liangyt123/stepharbor/src/workflow":
		default:
			t.Errorf("unexpected production dependency: %s", path)
		}
	}
}
