package stepharbor

import (
	"context"
	"errors"
	"fmt"
	"time"

	"stepharbor/src/search"
	"stepharbor/src/workflow"
)

// FanOut binds one bounded parallel round. Split returns work items and
// collect receives successful results in split order. Failed or cancelled
// children prevent collection; an empty split is rejected. It uses the same
// durable join engine as Search, without the extra round transition.
func FanOut[S, C, R any](a *App, name, version string, maxItems int, timeout time.Duration, split func(context.Context, S) ([]C, error), child *workflow.Plan[C, R], collect func(context.Context, S, []R) (S, error)) (*Handle[S, search.State[S, C]], error) {
	if a == nil || split == nil || collect == nil {
		return nil, errors.New("stepharbor: fan-out requires application, split and collect")
	}
	p, err := search.BuildFanOut(name, version, search.Limits{
		MaxRounds: 1, MaxPerRound: maxItems, MaxCandidates: maxItems, RoundTimeout: timeout,
	}, search.Strategy[S, C, R]{
		Generate: func(ctx context.Context, s S, limit int) ([]C, error) {
			items, err := split(ctx, s)
			if err != nil {
				return nil, err
			}
			if len(items) == 0 || len(items) > limit {
				return nil, errors.New("stepharbor: fan-out size outside configured bound")
			}
			return items, nil
		},
		Update: func(ctx context.Context, s S, rows []search.Evaluation[C, R]) (S, error) {
			results := make([]R, len(rows))
			for i, row := range rows {
				if row.Failed || row.Cancelled {
					return s, fmt.Errorf("stepharbor: fan-out child %d failed or cancelled: %s", i, row.Error)
				}
				results[i] = row.Value
			}
			return collect(ctx, s, results)
		},
		Stop: func(S) bool { return false },
	}, child, a.backend.join)
	if err != nil {
		return nil, err
	}
	return bindJoined(a, p, child, func(s S) search.State[S, C] { return search.State[S, C]{Data: s} })
}
