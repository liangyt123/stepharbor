package contract_test

import (
	"context"
	"errors"
	"fmt"
	redisbudget "github.com/liangyt123/stepharbor/plugins/budget/redis"
	sqlbudget "github.com/liangyt123/stepharbor/plugins/budget/sql"
	"github.com/liangyt123/stepharbor/src/budget"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	"github.com/redis/go-redis/v9"
)

func testStores(t *testing.T, run func(*testing.T, budget.Store)) {
	t.Helper()
	for _, backend := range []string{"sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			if backend == "redis" {
				addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
				if addr == "" {
					t.Skip("requires Redis")
				}
				client := redis.NewClient(&redis.Options{Addr: addr})
				defer client.Close()
				prefix := fmt.Sprintf("budget_%d", time.Now().UnixNano())
				s, err := redisbudget.NewRedis(client, prefix)
				if err != nil {
					t.Fatal(err)
				}
				defer func() {
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					iter := client.Scan(ctx, 0, "stepharbor:budget:v1:"+prefix+":*", 0).Iterator()
					for iter.Next(ctx) {
						if err := client.Unlink(ctx, iter.Val()).Err(); err != nil {
							t.Error(err)
						}
					}
					if err := iter.Err(); err != nil {
						t.Error(err)
					}
				}()
				run(t, s)
				return
			}
			db := scenariotest.Open(t, backend, "contract_budget_ledgers", "contract_budget_reservations")
			s, err := sqlbudget.NewSQL(db, "contract")
			if err != nil {
				t.Fatal(err)
			}
			if err := s.EnsureTables(context.Background()); err != nil {
				t.Fatal(err)
			}
			run(t, s)
		})
	}
}

func TestBudgetContract(t *testing.T) {
	testStores(t, func(t *testing.T, s budget.Store) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		wantErr := func(got, want error) {
			t.Helper()
			if !errors.Is(got, want) {
				t.Fatalf("error=%v want=%v", got, want)
			}
		}
		limit := budget.Units{Tokens: budget.MaxUnits - 1, CostMicros: 100, Experiments: 4, ComputeMillis: 1000}
		must(s.Create(ctx, "research", limit))
		must(s.Create(ctx, "research", limit))
		wantErr(s.Create(ctx, "research", budget.Units{}), budget.ErrConflict)
		hold := budget.Units{Tokens: budget.MaxUnits - 2, CostMicros: 30, Experiments: 2, ComputeMillis: 400}
		r, err := s.Reserve(ctx, "research", "first", hold)
		must(err)
		if r.State != budget.Reserved || r.Held != hold {
			t.Fatal(r)
		}
		r, err = s.Reserve(ctx, "research", "first", hold)
		must(err)
		if r.State != budget.Reserved {
			t.Fatal(r)
		}
		_, err = s.Reserve(ctx, "research", "first", budget.Units{})
		wantErr(err, budget.ErrConflict)
		_, err = s.Reserve(ctx, "research", "second", budget.Units{Tokens: 2})
		wantErr(err, budget.ErrExhausted)
		_, err = s.Settle(ctx, "research", "first", budget.Units{CostMicros: 31})
		wantErr(err, budget.ErrOverrun)
		snap, err := s.Snapshot(ctx, "research")
		must(err)
		if snap.Held != hold || snap.Spent != (budget.Units{}) || snap.Available().Tokens != 1 {
			t.Fatal(snap)
		}
		actual := budget.Units{Tokens: budget.MaxUnits - 3, CostMicros: 20, Experiments: 1, ComputeMillis: 300}
		r, err = s.Settle(ctx, "research", "first", actual)
		must(err)
		if r.State != budget.Settled || r.Actual != actual {
			t.Fatal(r)
		}
		r, err = s.Settle(ctx, "research", "first", actual)
		must(err)
		if r.State != budget.Settled {
			t.Fatal(r)
		}
		_, err = s.Settle(ctx, "research", "first", budget.Units{})
		wantErr(err, budget.ErrConflict)
		_, err = s.Release(ctx, "research", "first")
		wantErr(err, budget.ErrClosed)
		r, err = s.Reserve(ctx, "research", "first", hold)
		must(err)
		if r.State != budget.Settled {
			t.Fatal("closed key reopened")
		}
		_, err = s.Reserve(ctx, "research", "second", budget.Units{Tokens: 2, Experiments: 2})
		must(err)
		r, err = s.Release(ctx, "research", "second")
		must(err)
		if r.State != budget.Released {
			t.Fatal(r)
		}
		_, err = s.Release(ctx, "research", "second")
		must(err)
		_, err = s.Settle(ctx, "research", "second", budget.Units{})
		wantErr(err, budget.ErrClosed)
		snap, err = s.Snapshot(ctx, "research")
		must(err)
		if snap.Limit != limit || snap.Held != (budget.Units{}) || snap.Spent != actual || snap.Available() != limit.Sub(actual) {
			t.Fatal(snap)
		}
		_, err = s.Reserve(ctx, "missing", "first", budget.Units{Tokens: 1})
		wantErr(err, budget.ErrMissing)
		_, err = s.Reserve(ctx, "research", "invalid", budget.Units{Tokens: -1})
		wantErr(err, budget.ErrInvalid)
	})
}

func TestBudgetConcurrentReservations(t *testing.T) {
	testStores(t, func(t *testing.T, s budget.Store) {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		n := scenariotest.Size(100, 1000)
		capacity := n / 4
		limit := budget.Units{Tokens: int64(capacity * 100), CostMicros: int64(capacity * 5), Experiments: int64(capacity), ComputeMillis: int64(capacity * 10)}
		if err := s.Create(ctx, "race", limit); err != nil {
			t.Fatal(err)
		}
		request := budget.Units{Tokens: 100, CostMicros: 5, Experiments: 1, ComputeMillis: 10}
		var accepted atomic.Int64
		var wg sync.WaitGroup
		sem := make(chan struct{}, 16)
		start := time.Now()
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				key := fmt.Sprintf("experiment_%d", i)
				r, err := s.Reserve(ctx, "race", key, request)
				if errors.Is(err, budget.ErrExhausted) {
					return
				}
				if err != nil || r.State != budget.Reserved {
					t.Errorf("reserve %s: %+v %v", key, r, err)
					return
				}
				// Two attempts using the same identity must share one hold.
				if retry, err := s.Reserve(ctx, "race", key, request); err != nil || retry != r {
					t.Errorf("retry %s: %+v %v", key, retry, err)
					return
				}
				accepted.Add(1)
			}(i)
		}
		wg.Wait()
		snap, err := s.Snapshot(ctx, "race")
		if err != nil || accepted.Load() != int64(capacity) || snap.Held != limit || snap.Available() != (budget.Units{}) {
			t.Fatalf("accepted=%d limit=%+v snapshot=%+v err=%v", accepted.Load(), limit, snap, err)
		}
		t.Logf("SCENARIO_REPORT scenario=budget-reservation attempts=%d admitted=%d elapsed=%s attempts_per_second=%.2f", n, accepted.Load(), time.Since(start), float64(n)/time.Since(start).Seconds())
	})
}

func TestBudgetConcurrentSettleRelease(t *testing.T) {
	testStores(t, func(t *testing.T, s budget.Store) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		hold := budget.Units{Tokens: 100, Experiments: 1}
		if err := s.Create(ctx, "settle_race", hold); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Reserve(ctx, "settle_race", "tool", hold); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		errs := make(chan error, 2)
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, err := s.Settle(ctx, "settle_race", "tool", budget.Units{Tokens: 40, Experiments: 1})
			errs <- err
		}()
		go func() { defer wg.Done(); _, err := s.Release(ctx, "settle_race", "tool"); errs <- err }()
		wg.Wait()
		close(errs)
		success, closed := 0, 0
		for err := range errs {
			if err == nil {
				success++
			} else if errors.Is(err, budget.ErrClosed) {
				closed++
			} else {
				t.Fatal(err)
			}
		}
		if success != 1 || closed != 1 {
			t.Fatalf("success=%d closed=%d", success, closed)
		}
		snap, err := s.Snapshot(ctx, "settle_race")
		if err != nil {
			t.Fatal(err)
		}
		if snap.Held != (budget.Units{}) || snap.Spent != (budget.Units{}) && snap.Spent != (budget.Units{Tokens: 40, Experiments: 1}) {
			t.Fatal(snap)
		}
	})
}
