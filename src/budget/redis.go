package budget

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"strings"

	"github.com/redis/go-redis/v9"
)

//go:embed budget.lua
var lua string
var script = redis.NewScript(lua)

// Redis uses a per-ledger hash and one atomic script. Configure persistence
// and noeviction; reservation receipts must survive process restarts.
type Redis struct {
	client *redis.Client
	prefix string
}

func NewRedis(client *redis.Client, prefix string) (*Redis, error) {
	if client == nil || !prefixPattern.MatchString(prefix) {
		return nil, ErrInvalid
	}
	return &Redis{client, prefix}, nil
}

var _ Store = (*Redis)(nil)

func (s *Redis) run(ctx context.Context, id, key, op string, amount Units, target any) error {
	if err := check(id, key, amount); err != nil {
		return err
	}
	args, err := json.Marshal(amount.vector())
	if err != nil {
		return err
	}
	raw, err := script.Run(ctx, s.client, []string{"stepharbor:budget:v1:" + s.prefix + ":" + id}, op, key, args).Text()
	if err != nil {
		switch strings.TrimPrefix(err.Error(), "ERR ") {
		case "BUDGET_MISSING":
			return ErrMissing
		case "BUDGET_CONFLICT":
			return ErrConflict
		case "BUDGET_EXHAUSTED":
			return ErrExhausted
		case "BUDGET_OVERRUN":
			return ErrOverrun
		case "BUDGET_CLOSED":
			return ErrClosed
		case "BUDGET_INVALID":
			return ErrInvalid
		}
		return err
	}
	if target == nil {
		return nil
	}
	return json.Unmarshal([]byte(raw), target)
}

type redisSnapshot struct{ Limit, Held, Spent [4]int64 }
type redisReservation struct {
	State        State
	Held, Actual [4]int64
}

func (s *Redis) Create(ctx context.Context, id string, limit Units) error {
	return s.run(ctx, id, "create", "create", limit, nil)
}
func (s *Redis) Snapshot(ctx context.Context, id string) (Snapshot, error) {
	var r redisSnapshot
	err := s.run(ctx, id, "snapshot", "snapshot", Units{}, &r)
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{units(r.Limit), units(r.Held), units(r.Spent)}, nil
}
func (s *Redis) change(ctx context.Context, id, key, op string, amount Units) (Reservation, error) {
	var r redisReservation
	err := s.run(ctx, id, key, op, amount, &r)
	if err != nil {
		return Reservation{}, err
	}
	if r.State != Reserved && r.State != Settled && r.State != Released {
		return Reservation{}, errors.New("budget: invalid receipt state")
	}
	return Reservation{r.State, units(r.Held), units(r.Actual)}, nil
}
func (s *Redis) Reserve(ctx context.Context, id, key string, amount Units) (Reservation, error) {
	return s.change(ctx, id, key, "reserve", amount)
}
func (s *Redis) Settle(ctx context.Context, id, key string, actual Units) (Reservation, error) {
	return s.change(ctx, id, key, "settle", actual)
}
func (s *Redis) Release(ctx context.Context, id, key string) (Reservation, error) {
	return s.change(ctx, id, key, "release", Units{})
}
