package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"stepharbor/examples/internal/demoruntime"
	"stepharbor/src/batch"
	"stepharbor/src/operation"
	"stepharbor/src/queue"
	"stepharbor/src/resource"
	"stepharbor/src/workflow"
)

type record struct {
	ID    int
	Raw   string
	Value int
	Valid bool
}

type etlStore interface {
	queue.Store
	queue.Events
	queue.ResultReader
}

type summary struct {
	Total, Valid, Sum int
	Batches           int64
	Elapsed           time.Duration
}

// Process bounded windows with the existing Operation and Worker. The
// source generates deterministic input; the sink verifies every result.
func runETL(ctx context.Context, store etlStore, phases []int, onPhase func(int, time.Duration)) (summary, error) {
	var result summary
	mem, err := resource.NewBudget(8 * 1024)
	if err != nil {
		return result, err
	}
	metrics := &batch.Metrics{}
	cfg := batch.ProcessorConfig{Capacity: 16, Workers: 2, Options: batch.Options{MaxSize: 8, MaxWait: time.Millisecond, Metrics: metrics}}
	op, err := operation.New(operation.Config[record, record]{
		Name: "clean-transform", Batch: &cfg, Memory: mem, MemorySize: func(record) int64 { return 512 },
		HandleMany: func(_ context.Context, rows []record) []batch.Result[record] {
			out := make([]batch.Result[record], len(rows))
			for i, r := range rows {
				n, err := strconv.Atoi(strings.TrimSpace(r.Raw))
				r.Valid = err == nil && n >= 0
				if r.Valid {
					r.Value = n * 2
				}
				r.Raw = ""
				out[i].Value = r
			}
			return out
		},
	})
	if err != nil {
		return result, err
	}
	if err := op.Start(ctx); err != nil {
		return result, err
	}
	defer op.Close()
	p, err := workflow.Build(workflow.Spec[record, record]{Name: "etl", Version: "1", Start: "clean", Result: func(r record) record { return r },
		Steps: map[string]workflow.Step[record]{"clean": workflow.OperationStep(nil, op, func(r record) record { return r }, func(_ record, out record) (workflow.Outcome[record], error) { return workflow.Complete(out), nil })}})
	if err != nil {
		return result, err
	}
	w, err := p.NewWorker(store, store, demoruntime.Config(8))
	if err != nil {
		return result, err
	}
	stop := demoruntime.Start(ctx, w)
	defer stop()
	start := time.Now()
	for _, size := range phases {
		phaseStart := time.Now()
		for offset := 0; offset < size; {
			count := min(16, size-offset)
			for j := 0; j < count; j++ {
				id := result.Total + j
				raw := fmt.Sprintf(" %d ", id)
				if id%7 == 0 {
					raw = "invalid"
				}
				if err := store.Transact(ctx, func(tx queue.Transaction) error {
					return p.Enqueue(ctx, store, tx, fmt.Sprint(id), "etl", record{ID: id, Raw: raw}, time.Now())
				}); err != nil {
					return result, err
				}
			}
			for j := 0; j < count; j++ {
				id := result.Total + j
				r, err := p.AwaitResult(ctx, store, fmt.Sprint(id), 0)
				if err != nil {
					return result, err
				}
				if r.ID != id || r.Raw != "" || r.Valid != (id%7 != 0) {
					return result, fmt.Errorf("invalid record: %+v", r)
				}
				if r.Valid {
					if r.Value != id*2 {
						return result, fmt.Errorf("wrong transform: %+v", r)
					}
					result.Valid++
					result.Sum += r.Value
				}
			}
			result.Total += count
			offset += count
		}
		if onPhase != nil {
			onPhase(size, time.Since(phaseStart))
		}
	}
	result.Elapsed = time.Since(start)
	result.Batches = metrics.Batches.Load()
	if used, _ := mem.Stats(); used != 0 {
		return result, fmt.Errorf("memory permit leaked: %d", used)
	}
	if metrics.Items.Load() != int64(result.Total) || result.Batches < 1 {
		return result, fmt.Errorf("batch accounting mismatch")
	}
	return result, nil
}
