// Package retrieval scans candidate sources and returns scored top-K results.
package retrieval

import (
	"context"
	"errors"
	"fmt"

	"github.com/liangyt123/stepharbor/src/rank"
	"github.com/liangyt123/stepharbor/src/scheduler"
	"github.com/liangyt123/stepharbor/src/workflow"
)

// ShardedSource pages a query across independent source partitions. A page
// limit is a hard maximum for one storage request; an empty next cursor ends
// that shard. Implementations should return a stable, forward-only cursor.
type ShardedSource[Q, C any] interface {
	Shards(context.Context, Q) ([]string, error)
	Page(context.Context, Q, string, string, int) (items []C, next string, err error)
}

type Scored[C any] struct {
	Value C
	Score float64
}

type scanResult[C any] struct {
	item Scored[C]
	err  error
}

type ScanConfig[Q, C any] struct {
	PageSize    int
	Concurrency int
	Eligible    func(context.Context, Q, C) (bool, error)
	Score       func(context.Context, Q, C) (float64, error)
	Better      func(Scored[C], Scored[C]) bool
}

type Strategy[Q, C any] struct {
	source ShardedSource[Q, C]
	config ScanConfig[Q, C]
}

func NewStrategy[Q, C any](source ShardedSource[Q, C], config ScanConfig[Q, C]) (*Strategy[Q, C], error) {
	if source == nil || config.Score == nil || config.Better == nil {
		return nil, errors.New("retrieval: source, score, and ordering are required")
	}
	if config.PageSize < 0 || config.Concurrency < 0 {
		return nil, errors.New("retrieval: negative scan limits")
	}
	if config.PageSize == 0 {
		config.PageSize = 100
	}
	if config.Concurrency == 0 {
		config.Concurrency = 4
	}
	return &Strategy[Q, C]{source: source, config: config}, nil
}

func (s *Strategy[Q, C]) TopK(ctx context.Context, query Q, k int) ([]Scored[C], error) {
	return ScanTopK(ctx, s.source, query, k, s.config)
}

// TopKStep adapts a strategy into a typed workflow stage. The application
// projects its query from state and decides how ranked candidates update state.
func TopKStep[S, Q, C any](next []string, strategy *Strategy[Q, C], limit int, query func(S) Q, apply func(S, []Scored[C]) S) workflow.Step[S] {
	var call func(context.Context, Q) ([]Scored[C], error)
	if strategy != nil {
		call = func(ctx context.Context, q Q) ([]Scored[C], error) {
			return strategy.TopK(ctx, q, limit)
		}
	}
	var update func(S, []Scored[C]) (workflow.Outcome[S], error)
	if apply != nil {
		update = func(state S, ranked []Scored[C]) (workflow.Outcome[S], error) {
			return workflow.Continue(apply(state, ranked)), nil
		}
	}
	return workflow.CallStep(next, call, query, update, errors.New("retrieval: strategy, query projection, and state update are required"))
}

// ScanTopK scans every source shard without loading the full candidate set.
// Each Page request uses the configured page size (100 by default), and memory
// use is O(k). This is suitable for full scans when no index can safely exclude
// candidates; callers should still partition data so one slow shard does not
// make a hot query.
func ScanTopK[Q, C any](ctx context.Context, source ShardedSource[Q, C], query Q, k int, cfg ScanConfig[Q, C]) ([]Scored[C], error) {
	if source == nil || k < 1 || cfg.Score == nil || cfg.Better == nil {
		return nil, errors.New("retrieval: source, positive k, score, and ordering are required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cfg.PageSize < 0 || cfg.Concurrency < 0 {
		return nil, errors.New("retrieval: negative scan limits")
	}
	pageSize := cfg.PageSize
	if pageSize <= 0 {
		pageSize = 100
	}
	shards, err := source.Shards(ctx, query)
	if err != nil {
		return nil, err
	}
	if len(shards) == 0 {
		return nil, nil
	}
	workers := cfg.Concurrency
	if workers <= 0 {
		workers = 4
	}
	if workers > len(shards) {
		workers = len(shards)
	}
	scanCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	shardJobs := make(chan string)
	results := make(chan scanResult[C], workers)
	runShard := func(scanCtx context.Context) {
		for shard := range shardJobs {
			cursor := ""
			for scanCtx.Err() == nil {
				items, next, err := source.Page(scanCtx, query, shard, cursor, pageSize)
				if err != nil {
					sendScanResult(scanCtx, results, scanResult[C]{err: fmt.Errorf("retrieval: read shard %q: %w", shard, err)})
					return
				}
				if len(items) > pageSize {
					sendScanResult(scanCtx, results, scanResult[C]{err: fmt.Errorf("retrieval: shard %q returned %d items for limit %d", shard, len(items), pageSize)})
					return
				}
				for _, item := range items {
					if cfg.Eligible != nil {
						ok, err := cfg.Eligible(scanCtx, query, item)
						if err != nil {
							sendScanResult(scanCtx, results, scanResult[C]{err: err})
							return
						}
						if !ok {
							continue
						}
					}
					score, err := cfg.Score(scanCtx, query, item)
					if err != nil {
						sendScanResult(scanCtx, results, scanResult[C]{err: err})
						return
					}
					if !sendScanResult(scanCtx, results, scanResult[C]{item: Scored[C]{Value: item, Score: score}}) {
						return
					}
				}
				if next == "" {
					break
				}
				if next == cursor {
					sendScanResult(scanCtx, results, scanResult[C]{err: fmt.Errorf("retrieval: shard %q cursor did not advance", shard)})
					return
				}
				cursor = next
			}
			if scanCtx.Err() != nil {
				return
			}
		}
	}
	go func() {
		defer close(shardJobs)
		for _, shard := range shards {
			select {
			case shardJobs <- shard:
			case <-scanCtx.Done():
				return
			}
		}
	}()
	go func() {
		defer close(results)
		scheduler.RunTasks(scanCtx, scheduler.Task{Copies: workers, Run: runShard})
	}()
	best := make([]Scored[C], 0, k)
	var scanErr error
	for result := range results {
		if result.err != nil {
			if scanErr == nil {
				scanErr = result.err
				cancel()
			}
			continue
		}
		if scanErr == nil {
			best = rank.InsertTopK(best, result.item, k, cfg.Better)
		}
	}
	if scanErr != nil {
		return nil, scanErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return best, nil
}

func sendScanResult[C any](ctx context.Context, out chan<- scanResult[C], result scanResult[C]) bool {
	select {
	case out <- result:
		return true
	case <-ctx.Done():
		return false
	}
}
