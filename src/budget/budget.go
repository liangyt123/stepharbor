// Package budget implements opt-in durable cumulative resource accounting.
// It is independent of the worker's instantaneous resource scheduler.
package budget

import (
	"context"
	"errors"
	"regexp"
)

// Fixed point, nonnegative integers: no floating point money or tokens.
// The cap keeps sums and differences exact on both SQL and Redis Lua.
const MaxUnits int64 = 1 << 50

type Units struct {
	Tokens        int64
	CostMicros    int64
	Experiments   int64
	ComputeMillis int64
}

func (u Units) Vector() [4]int64 {
	return [4]int64{u.Tokens, u.CostMicros, u.Experiments, u.ComputeMillis}
}
func UnitsFromVector(v [4]int64) Units { return Units{v[0], v[1], v[2], v[3]} }
func (u Units) Valid() bool {
	for _, n := range u.Vector() {
		if n < 0 || n > MaxUnits {
			return false
		}
	}
	return true
}
func (u Units) Fits(limit Units) bool {
	v, l := u.Vector(), limit.Vector()
	for i := range v {
		if v[i] > l[i] {
			return false
		}
	}
	return true
}
func (u Units) Add(other Units) Units {
	v, o := u.Vector(), other.Vector()
	for i := range v {
		v[i] += o[i]
	}
	return UnitsFromVector(v)
}
func (u Units) Sub(other Units) Units {
	v, o := u.Vector(), other.Vector()
	for i := range v {
		v[i] -= o[i]
	}
	return UnitsFromVector(v)
}

var (
	ErrInvalid   = errors.New("budget: invalid request")
	ErrMissing   = errors.New("budget: ledger or reservation missing")
	ErrConflict  = errors.New("budget: idempotency conflict")
	ErrExhausted = errors.New("budget: insufficient available UnitsFromVector")
	ErrOverrun   = errors.New("budget: actual usage exceeds reservation")
	ErrClosed    = errors.New("budget: reservation already closed")
)

type Snapshot struct {
	Limit Units
	Held  Units
	Spent Units
}

func (s Snapshot) Available() Units { return s.Limit.Sub(s.Held).Sub(s.Spent) }

type State string

const (
	Reserved State = "reserved"
	Settled  State = "settled"
	Released State = "released"
)

type Reservation struct {
	State  State
	Held   Units
	Actual Units
}

// Store is a durable ledger. Create and all mutations are idempotent when
// called with identical identities and values. A Reserve retry returns its
// original reservation, including its closed state, never allocates twice.
// Callers must not launch work from a closed reservation. An open receipt
// alone is not an exclusive execution lease; use workflow fences and the
// external provider's idempotency keys for side effects.
type Store interface {
	Create(context.Context, string, Units) error
	Reserve(context.Context, string, string, Units) (Reservation, error)
	Settle(context.Context, string, string, Units) (Reservation, error)
	Release(context.Context, string, string) (Reservation, error)
	Snapshot(context.Context, string) (Snapshot, error)
}

var identity = regexp.MustCompile("^[a-z0-9_-]{1,128}$")

type Operation string

const (
	OpReserve Operation = "reserve"
	OpSettle  Operation = "settle"
	OpRelease Operation = "release"
)

func ValidateRequest(ledger, key string, amount Units) error {
	if !identity.MatchString(ledger) || !identity.MatchString(key) || !amount.Valid() {
		return ErrInvalid
	}
	return nil
}

// Mutate is the reference ledger state machine. The Redis script implements
// the same contract and is exercised by shared backend contract tests.
func Mutate(s Snapshot, prior *Reservation, op Operation, amount Units) (Snapshot, Reservation, error) {
	if !amount.Valid() || (op != OpReserve && op != OpSettle && op != OpRelease) {
		return s, Reservation{}, ErrInvalid
	}

	if op == OpReserve {
		if prior != nil {
			if prior.Held != amount {
				return s, Reservation{}, ErrConflict
			}
			return s, *prior, nil
		}
		if !amount.Fits(s.Available()) {
			return s, Reservation{}, ErrExhausted
		}
		s.Held = s.Held.Add(amount)
		return s, Reservation{State: Reserved, Held: amount}, nil
	}
	if prior == nil {
		return s, Reservation{}, ErrMissing
	}
	r := *prior
	if op == OpSettle {
		if r.State == Settled {
			if r.Actual != amount {
				return s, Reservation{}, ErrConflict
			}
			return s, r, nil
		}
		if r.State != Reserved {
			return s, Reservation{}, ErrClosed
		}
		if !amount.Fits(r.Held) {
			return s, Reservation{}, ErrOverrun
		}
		s.Held = s.Held.Sub(r.Held)
		s.Spent = s.Spent.Add(amount)
		r.State, r.Actual = Settled, amount
		return s, r, nil
	}
	if r.State == Released {
		return s, r, nil
	}
	if r.State != Reserved {
		return s, Reservation{}, ErrClosed
	}
	s.Held = s.Held.Sub(r.Held)
	r.State = Released
	return s, r, nil
}

// ValidIdentity reports whether id meets the ledger identity contract.
func ValidIdentity(id string) bool { return identity.MatchString(id) }
