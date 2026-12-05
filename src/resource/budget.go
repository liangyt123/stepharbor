// Package resource provides weighted admission budgets for estimated memory use.
package resource

import (
	"context"
	"errors"
	"sync"
)

var ErrBudgetExceeded = errors.New("resource: request exceeds budget")

// Budget bounds concurrent estimated bytes. It is an admission limit, not a
// hard Go heap limit; callers must provide conservative estimates.
type Budget struct {
	mu     sync.Mutex
	limit  int64
	used   int64
	change chan struct{}
}

func NewBudget(limit int64) (*Budget, error) {
	if limit < 1 {
		return nil, errors.New("resource: budget must be positive")
	}
	return &Budget{limit: limit, change: make(chan struct{})}, nil
}

func (b *Budget) Acquire(ctx context.Context, amount int64) (func(), error) {
	if b == nil || ctx == nil || amount < 0 {
		return nil, errors.New("resource: invalid budget request")
	}
	if amount == 0 {
		return func() {}, nil
	}
	if amount > b.limit {
		return nil, ErrBudgetExceeded
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		b.mu.Lock()
		if amount <= b.limit-b.used {
			b.used += amount
			b.mu.Unlock()
			var once sync.Once
			return func() {
				once.Do(func() {
					b.mu.Lock()
					b.used -= amount
					close(b.change)
					b.change = make(chan struct{})
					b.mu.Unlock()
				})
			}, nil
		}
		changed := b.change
		b.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		}
	}
}

func (b *Budget) Stats() (used, limit int64) {
	if b == nil {
		return 0, 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used, b.limit
}
