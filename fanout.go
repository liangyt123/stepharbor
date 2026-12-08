package stepharbor

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/liangyt123/stepharbor/src/recovery"
	"github.com/liangyt123/stepharbor/src/search"
	"github.com/liangyt123/stepharbor/src/workflow"
)

// FanOutResult exposes only the domain result and one-round execution status.
// TimedOut does not imply that child effects have stopped.
type FanOutResult[S any] struct {
	Data      S
	Issued    int
	Completed bool
	TimedOut  bool
}

// FanOut binds one bounded parallel round. Split returns work items and
// collect receives successful results in split order. Failed or cancelled
// children prevent collection; an empty split is rejected. It uses the same
// durable join engine as Search, without the extra round transition.
func FanOut[S, C, R any](a *App, name, version string, maxItems int, timeout time.Duration, split func(context.Context, S) ([]C, error), child *workflow.Plan[C, R], collect func(context.Context, S, []R) (S, error)) (*Handle[S, FanOutResult[S]], error) {
	if a == nil || split == nil || collect == nil {
		return nil, errors.New("stepharbor: fan-out requires application, split and collect")
	}
	p, err := search.Build(name, version, search.Limits{
		MaxRounds: 1, MaxPerRound: maxItems, MaxCandidates: maxItems, RoundTimeout: timeout,
	}, search.Strategy[S, C, R]{
		Generate: func(ctx context.Context, s S, limit int) ([]C, error) {
			items, err := split(ctx, s)
			if err != nil {
				return nil, err
			}
			if len(items) == 0 || len(items) > limit {
				return nil, recovery.Permanent(errors.New("stepharbor: fan-out size outside configured bound"))
			}
			return items, nil
		},
		Update: func(ctx context.Context, s S, rows []search.Evaluation[C, R]) (S, error) {
			results := make([]R, len(rows))
			for i, row := range rows {
				if row.Failed || row.Cancelled {
					return s, recovery.Permanent(fmt.Errorf("stepharbor: fan-out child %d failed or cancelled: %s", i, row.Error))
				}
				results[i] = row.Value
			}
			return collect(ctx, s, results)
		},
		Stop: func(S) bool { return false },
	}, child, a.backend.join, search.WithSingleRound())
	if err != nil {
		return nil, err
	}
	h, err := bindJoined(a, p, child, func(s S) search.State[S, C] { return search.State[S, C]{Data: s} })
	if err != nil {
		return nil, err
	}
	// Project the existing checkpoint on reads; no second persistence or
	// execution path is introduced. A timed-out group remains cancellable.
	return &Handle[S, FanOutResult[S]]{
		app: h.app, name: h.name, version: h.version, newJob: h.newJob,
		await: func(ctx context.Context, id string) (FanOutResult[S], error) {
			result, err := h.await(ctx, id)
			if err != nil {
				return FanOutResult[S]{}, err
			}
			return FanOutResult[S]{Data: result.Data, Issued: result.Issued, Completed: result.Status == search.Converged, TimedOut: result.Status == search.TimedOut}, nil
		},
	}, nil
}
