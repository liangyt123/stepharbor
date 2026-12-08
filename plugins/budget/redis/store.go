package redisbudget

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"github.com/liangyt123/stepharbor/src/budget"
	"regexp"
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
		return nil, budget.ErrInvalid
	}
	return &Redis{client, prefix}, nil
}

var _ budget.Store = (*Redis)(nil)

func (s *Redis) run(ctx context.Context, id, key, op string, amount budget.Units, target any) error {
	if err := budget.ValidateRequest(id, key, amount); err != nil {
		return err
	}
	args, err := json.Marshal(amount.Vector())
	if err != nil {
		return err
	}
	raw, err := script.Run(ctx, s.client, []string{"stepharbor:budget:v1:" + s.prefix + ":" + id}, op, key, args).Text()
	if err != nil {
		switch strings.TrimPrefix(err.Error(), "ERR ") {
		case "BUDGET_MISSING":
			return budget.ErrMissing
		case "BUDGET_CONFLICT":
			return budget.ErrConflict
		case "BUDGET_EXHAUSTED":
			return budget.ErrExhausted
		case "BUDGET_OVERRUN":
			return budget.ErrOverrun
		case "BUDGET_CLOSED":
			return budget.ErrClosed
		case "BUDGET_INVALID":
			return budget.ErrInvalid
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
	State        budget.State
	Held, Actual [4]int64
}

func (s *Redis) Create(ctx context.Context, id string, limit budget.Units) error {
	return s.run(ctx, id, "create", "create", limit, nil)
}
func (s *Redis) Snapshot(ctx context.Context, id string) (budget.Snapshot, error) {
	var r redisSnapshot
	err := s.run(ctx, id, "snapshot", "snapshot", budget.Units{}, &r)
	if err != nil {
		return budget.Snapshot{}, err
	}
	return budget.Snapshot{Limit: budget.UnitsFromVector(r.Limit), Held: budget.UnitsFromVector(r.Held), Spent: budget.UnitsFromVector(r.Spent)}, nil
}
func (s *Redis) change(ctx context.Context, id, key, op string, amount budget.Units) (budget.Reservation, error) {
	var r redisReservation
	err := s.run(ctx, id, key, op, amount, &r)
	if err != nil {
		return budget.Reservation{}, err
	}
	if r.State != budget.Reserved && r.State != budget.Settled && r.State != budget.Released {
		return budget.Reservation{}, errors.New("budget: invalid receipt state")
	}
	return budget.Reservation{State: r.State, Held: budget.UnitsFromVector(r.Held), Actual: budget.UnitsFromVector(r.Actual)}, nil
}
func (s *Redis) Reserve(ctx context.Context, id, key string, amount budget.Units) (budget.Reservation, error) {
	return s.change(ctx, id, key, "reserve", amount)
}
func (s *Redis) Settle(ctx context.Context, id, key string, actual budget.Units) (budget.Reservation, error) {
	return s.change(ctx, id, key, "settle", actual)
}
func (s *Redis) Release(ctx context.Context, id, key string) (budget.Reservation, error) {
	return s.change(ctx, id, key, "release", budget.Units{})
}

var prefixPattern = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]{0,39}$")
