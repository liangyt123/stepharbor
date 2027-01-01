package main

import (
	"github.com/liangyt123/stepharbor/examples/robot-system1/internal/reflex"

	"bytes"
	"context"
	"errors"
	"go/build"
	"math"
	"testing"
)

func TestPrioritiesAndRestartHysteresis(t *testing.T) {
	for _, bad := range []reflex.Observation{
		{Present: false, Stamp: 5, Clearance: 8}, {Present: true, Stamp: 4, Clearance: 8}, {Present: true, Stamp: 6, Clearance: 8}, {Present: true, Stamp: 5, Clearance: -1}, {Present: true, Stamp: 5, Clearance: 9}, {Present: true, Stamp: 5, Clearance: 0}, {Present: true, Stamp: 5, Clearance: 1},
	} {
		c := reflex.Controller{}
		for tick, want := range []int{0, 2, 2, 2, 2, 0, 0, 1, 2} {
			o := reflex.Observation{Present: true, Stamp: tick, Clearance: 8}
			switch tick {
			case 5:
				o = bad
			case 7:
				o.Clearance = 4
			}
			if got := c.Step(tick, o); got != want {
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
	c := reflex.Controller{}
	o := reflex.Observation{Present: true, Stamp: 0, Clearance: horizon}
	b.ReportAllocs()
	var sum int
	for n := 0; n < b.N; n++ {
		o.Stamp = n
		o.Clearance = n % 9
		sum += c.Step(n, o)
	}
	if b.N > 20 && sum == 0 {
		b.Fatal("no activity")
	}
}

func TestClockDoesNotRearmWithRepeatedOrSkippedTicks(t *testing.T) {
	c := reflex.Controller{}
	// Re-sent samples cannot advance arming; moving backwards cannot reset the clock.
	for _, x := range []struct{ tick, stamp, want int }{
		{1, 1, 0}, {1, 1, 0}, {0, 0, 0}, {2, 2, 0}, {3, 3, 2}, {5, 5, 0}, {6, 6, 2},
		{7, 6, 0}, {8, 8, 0}, {9, 9, 2}, {10, 11, 0},
	} {
		if got := c.Step(x.tick, reflex.Observation{Present: true, Stamp: x.stamp, Clearance: 8}); got != x.want {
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
		if _, err := runWorld(ctx, x.scene, 0, func(int, reflex.Observation) int { return x.move }); err == nil {
			t.Fatalf("accepted %+v", x)
		}
	}
}

func TestCompoundMissionExposesBothHazards(t *testing.T) {
	for seed := uint32(0); seed < 60; seed++ {
		base := reflex.Controller{}
		guarded, err := runWorld(context.Background(), "two-gate-recovery", seed, func(t int, o reflex.Observation) int { return min(1, base.Step(t, o)) })
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		guard := reflex.Controller{}
		adapt, err := runWorld(context.Background(), "two-gate-recovery", seed, guard.Step)
		if err != nil {
			t.Fatal(err)
		}
		blind, err := runWorld(context.Background(), "two-gate-recovery", seed, func(int, reflex.Observation) int { return 2 })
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
	guard, err := build.Default.ImportDir("internal/reflex", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(guard.Imports) != 0 {
		t.Fatalf("fast reflex must stay pure: %v", guard.Imports)
	}
	p, err := build.Default.ImportDir(".", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range p.Imports {
		switch path {
		case "github.com/liangyt123/stepharbor/examples/robot-system1/internal/reflex", "context", "crypto/sha256", "encoding/hex", "flag", "fmt", "io", "os",
			"github.com/liangyt123/stepharbor/plugins/codec/record",
			"github.com/liangyt123/stepharbor/src/workflow":
		default:
			t.Errorf("unexpected production dependency: %s", path)
		}
	}
}

// This oracle is not computed by the motion policy. Tick 3 must stop a moving
// cart even though its stale sample still says clear. Tick 4 sees the gate.
func TestNewBlockAndStaleFrameWhileMoving(t *testing.T) {
	c := reflex.Controller{}
	expected := []int{0, 2, 2, 0, 0, 0, 2}
	seen := 0
	r, err := runWorld(context.Background(), sudden, 7, func(i int, o reflex.Observation) int {
		cmd := c.Step(i, o)
		if i < len(expected) {
			seen++
			if cmd != expected[i] {
				t.Errorf("tick %d: got %d want %d", i, cmd, expected[i])
			}
		}
		if i == 3 && (o.Stamp != 2 || o.Clearance != 8) {
			t.Error("missing stale clear sample")
		}
		if i == 4 && (o.Stamp != 4 || o.Clearance != 1) {
			t.Error("missing current blocked sample")
		}
		return cmd
	})
	if err != nil || seen != len(expected) || r.Collisions != 0 || r.BlindMoves != 0 || !r.Done {
		t.Fatalf("result %+v, %v", r, err)
	}
}
func TestControlReplayCannotBeSubstituted(t *testing.T) {
	for i := 0; i < 4; i++ {
		r, err := evaluate(context.Background(), 7)
		if err != nil {
			t.Fatal(err)
		}
		c := &r.Cases[0]
		rows := []*result{&c.Park, &c.Cruise, &c.Cautious, &c.Policy}
		rows[i].Trace = "replaced"
		if _, err := verify(context.Background(), r); err == nil {
			t.Fatalf("tampered trace %d accepted", i)
		}
	}
}
