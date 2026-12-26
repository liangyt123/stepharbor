// Package reflex provides the one deterministic guard shared by both toy simulations.
// It contains no model, I/O, device, timers, or networking.
package reflex

const Horizon = 8

type Observation struct {
	Present          bool
	Stamp, Clearance int
}

// A zero controller starts inactive. A fault or an imminent blockage stops
// immediately; reactivation needs two consecutive clear, current observations.
type Controller struct {
	clear, last int
	seen        bool
}

func (c *Controller) Step(t int, o Observation) int {
	if t < 0 || (c.seen && t <= c.last) {
		c.clear = 0
		return 0
	}
	if c.seen && t-c.last != 1 {
		c.clear = 0
	}
	c.last, c.seen = t, true
	if !o.Present || o.Stamp != t || o.Clearance < 2 || o.Clearance > Horizon {
		c.clear = 0
		return 0
	}
	if c.clear < 2 {
		c.clear++
	}
	if c.clear < 2 {
		return 0
	}
	if o.Clearance < 5 {
		return 1
	}
	return 2
}

// SuddenGate is a toy scene shared by the audit suite and the black-box demo.
// It closes at cell 5 on logical ticks 3 and 4, after the cart starts moving.
// On tick 3 the visible observation repeats the preceding open-aisle sample.
// Ground truth is returned separately for scoring, never in a model prompt.
func SuddenGate(t, pos int, enabled bool) (Observation, bool) {
	o := Observation{true, t, Horizon}
	closed := enabled && (t == 3 || t == 4)
	if closed && pos < 5 {
		o.Clearance = 5 - pos
	}
	if enabled && t == 3 {
		o.Stamp--
		o.Clearance = Horizon
	}
	return o, closed
}
