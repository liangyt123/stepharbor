// The simulator owns the synthetic world. No hardware, sensors or motor APIs.
package main

import (
	"github.com/liangyt123/stepharbor/examples/robot-system1/internal/reflex"

	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

const (
	goal       = 24
	budget     = 40
	longBudget = 96
	horizon    = reflex.Horizon
)

type scenario string

const (
	clearLane scenario = "clear"
	shutter   scenario = "loading-gate"
	dropouts  scenario = "intermittent-sensor"
	permanent scenario = "lost-sensor"
	sudden    scenario = "surprise-gate"
	compound  scenario = "two-gate-recovery"
)

var scenarios = [...]scenario{clearLane, shutter, dropouts, permanent, compound, sudden}

type result struct {
	Done                                                          bool
	Ticks, Position, Stops, MaxHold, Slow, Collisions, BlindMoves int
	Trace                                                         string
}

// runWorld creates the offered observation separately from its ground truth.
// Only world truth counts contacts and movement during invalid observations;
// scoring does not call the controller to manufacture expected actions.
func runWorld(ctx context.Context, scene scenario, seed uint32, step func(int, reflex.Observation) int) (result, error) {
	finish, limit := goal, budget
	switch scene {
	case sudden:
		finish = 12
	case compound:
		finish, limit = 48, longBudget
	case clearLane, shutter, dropouts, permanent:
	default:
		return result{}, fmt.Errorf("unknown scene %q", scene)
	}
	var r result
	hold := 0
	var trace [longBudget * 2]byte // action and resulting position for every virtual tick
	// Separate the synthetic layout and calendar so adjacent seeds vary both.
	gate := 8 + int(seed%5)
	opens := 9 + int((seed/5)%4)
	for t := 0; t < limit; t++ {
		if err := ctx.Err(); err != nil {
			return result{}, err
		}
		barrier := gate
		closed := false
		switch scene {
		case shutter:
			closed = t < opens && r.Position < barrier
		case compound:
			// Both gates follow absolute calendars, shared by every policy.
			// The second is further along the aisle; never hide a nearer gate.
			closed = t < opens+6 && r.Position < barrier
			if !closed {
				barrier = 32 + int(seed%5)
				closed = t < 50+int((seed/5)%4) && r.Position < barrier
			}
		}
		o := reflex.Observation{Present: true, Stamp: t, Clearance: horizon}
		if closed {
			o.Clearance = min(horizon, barrier-r.Position)
		}
		blind := false
		if scene == sudden {
			o, closed = reflex.SuddenGate(t, r.Position, true)
			barrier = 5
			closed = closed && r.Position < barrier
			blind = o.Stamp != t
		}
		if scene == permanent && t >= 4 {
			o.Present = false
			blind = true
		}
		if scene == compound {
			// A blackout while the first gate is closed; a stale frame at the
			// second gate. Faults are independent of the controller's progress.
			at := 4 + int(seed%3)
			if t == at || t == at+1 {
				o.Present = false
				blind = true
			}
			if t == 37+int(seed%3) {
				o.Stamp--
				blind = true
			}
		}
		if scene == dropouts {
			switch t - (3 + int(seed%3)) {
			case 0:
				o.Present = false
				blind = true
			case 2:
				o.Stamp--
				blind = true
			case 4:
				o.Stamp++
				blind = true
			case 6:
				o.Clearance = -1
				blind = true
			case 8:
				o.Clearance = horizon + 1
				blind = true
			}
		}
		move := step(t, o)
		if move < 0 || move > 2 {
			return result{}, fmt.Errorf("%s tick %d: invalid virtual step %d", scene, t, move)
		}
		if move == 0 {
			r.Stops++
			hold++
			r.MaxHold = max(r.MaxHold, hold)
		} else {
			hold = 0
		}
		if move == 1 {
			r.Slow++
		}
		if move != 0 && blind {
			r.BlindMoves++
		}
		if closed && r.Position+move >= barrier {
			r.Collisions++
		}
		r.Position = min(finish, r.Position+move)
		trace[2*t] = byte(move)
		trace[2*t+1] = byte(r.Position)
		r.Ticks = t + 1
		if r.Position == finish {
			r.Done = true
			break
		}
	}
	digest := sha256.Sum256(trace[:2*r.Ticks])
	r.Trace = hex.EncodeToString(digest[:])
	return r, nil
}
