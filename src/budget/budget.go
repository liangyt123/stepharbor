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

func (u Units) vector() [4]int64 {
	return [4]int64{u.Tokens, u.CostMicros, u.Experiments, u.ComputeMillis}
}
func units(v [4]int64) Units { return Units{v[0], v[1], v[2], v[3]} }
func (u Units) valid() bool {
	for _, n := range u.vector() {
		if n < 0 || n > MaxUnits {
			return false
		}
	}
	return true
}
func (u Units) fits(limit Units) bool {
	v, l := u.vector(), limit.vector()
	for i := range v {
		if v[i] > l[i] {
			return false
		}
	}
	return true
}
func (u Units) add(other Units) Units {
	v, o := u.vector(), other.vector()
	for i := range v {
		v[i] += o[i]
	}
	return units(v)
}
func (u Units) sub(other Units) Units {
	v, o := u.vector(), other.vector()
	for i := range v {
		v[i] -= o[i]
	}
	return units(v)
}

var (
	ErrInvalid   = errors.New("budget: invalid request")
	ErrMissing   = errors.New("budget: ledger or reservation missing")
	ErrConflict  = errors.New("budget: idempotency conflict")
	ErrExhausted = errors.New("budget: insufficient available units")
	ErrOverrun   = errors.New("budget: actual usage exceeds reservation")
	ErrClosed    = errors.New("budget: reservation already closed")
)

type Snapshot struct {
	Limit Units
	Held  Units
	Spent Units
}

func (s Snapshot) Available() Units { return s.Limit.sub(s.Held).sub(s.Spent) }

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
var prefixPattern = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]{0,39}$")

type operation string

const (
	opReserve operation = "reserve"
	opSettle  operation = "settle"
	opRelease operation = "release"
)

func check(ledger, key string, amount Units) error {
	if !identity.MatchString(ledger) || !identity.MatchString(key) || !amount.valid() {
		return ErrInvalid
	}
	return nil
}

// mutate is the SQL reference state machine. The Redis script implements
// the same contract and is exercised by shared backend contract tests.
func mutate(s Snapshot, prior *Reservation, op operation, amount Units) (Snapshot, Reservation, error) {
	if op == opReserve {
		if prior != nil {
			if prior.Held != amount {
				return s, Reservation{}, ErrConflict
			}
			return s, *prior, nil
		}
		if !amount.fits(s.Available()) {
			return s, Reservation{}, ErrExhausted
		}
		s.Held = s.Held.add(amount)
		return s, Reservation{State: Reserved, Held: amount}, nil
	}
	if prior == nil {
		return s, Reservation{}, ErrMissing
	}
	r := *prior
	if op == opSettle {
		if r.State == Settled {
			if r.Actual != amount {
				return s, Reservation{}, ErrConflict
			}
			return s, r, nil
		}
		if r.State != Reserved {
			return s, Reservation{}, ErrClosed
		}
		if !amount.fits(r.Held) {
			return s, Reservation{}, ErrOverrun
		}
		s.Held = s.Held.sub(r.Held)
		s.Spent = s.Spent.add(amount)
		r.State, r.Actual = Settled, amount
		return s, r, nil
	}
	if r.State == Released {
		return s, r, nil
	}
	if r.State != Reserved {
		return s, Reservation{}, ErrClosed
	}
	s.Held = s.Held.sub(r.Held)
	r.State = Released
	return s, r, nil
}
