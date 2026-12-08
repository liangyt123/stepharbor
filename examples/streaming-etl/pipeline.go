package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/liangyt123/stepharbor"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/batch"
	"github.com/liangyt123/stepharbor/src/lifecycle"
	"github.com/liangyt123/stepharbor/src/operation"
	"github.com/liangyt123/stepharbor/src/resource"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type record struct {
	ID    int
	Raw   string
	Value int
	Valid bool
}

type summary struct {
	Total, Valid, Sum int
	Batches           int64
	Elapsed           time.Duration
}

// Process bounded windows with the existing Operation and Application.
// The source generates deterministic input; the sink verifies every result.
func runETL(ctx context.Context, storage stepharbor.Storage, phases []int, onPhase func(int, time.Duration)) (summary, error) {
	var result summary
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: storage, Workers: 8, RecordCodec: recordcodec.RecordOptions{}})
	if err != nil {
		return result, err
	}
	defer app.Close()
	handle, mem, metrics, err := bindETL(app)
	if err != nil {
		return result, err
	}
	if err := app.Start(ctx); err != nil {
		return result, err
	}
	start := time.Now()
	for _, size := range phases {
		phaseStart := time.Now()
		for offset := 0; offset < size; {
			count := min(16, size-offset)
			items := make([]stepharbor.Submission[record], 0, count)
			for j := 0; j < count; j++ {
				id := result.Total + j
				raw := fmt.Sprintf(" %d ", id)
				if id%7 == 0 {
					raw = "invalid"
				}
				items = append(items, stepharbor.Submission[record]{ID: fmt.Sprint(id), Input: record{ID: id, Raw: raw}})
			}
			if err := handle.SubmitBatch(ctx, items); err != nil {
				return result, err
			}
			for j := 0; j < count; j++ {
				id := result.Total + j
				r, err := handle.Await(ctx, fmt.Sprint(id))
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

// bindETL owns the shared transform operation for the application lifetime.
func bindETL(app *stepharbor.App) (*stepharbor.Handle[record, record], *resource.Budget, *batch.Metrics, error) {
	mem, err := resource.NewBudget(8 * 1024)
	if err != nil {
		return nil, nil, nil, err
	}
	metrics := &batch.Metrics{}
	cfg := batch.ProcessorConfig{Capacity: 16, Workers: 2, Options: batch.Options{MaxSize: 8, MaxWait: time.Millisecond, Metrics: metrics}}
	op, err := operation.New(operation.Config[record, record]{
		Name: "clean-transform", Batch: &cfg, Memory: mem, MemorySize: func(record) int64 { return 512 },
		HandleMany: func(_ context.Context, rows []record) []batch.Result[record] {
			out := make([]batch.Result[record], len(rows))
			for i, r := range rows {
				n, err := strconv.Atoi(strings.TrimSpace(r.Raw))
				r.Valid = err == nil && n >= 0 && n <= int(^uint(0)>>1)/2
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
		return nil, nil, nil, err
	}
	p, err := workflow.Build(workflow.Spec[record, record]{Codec: recordcodec.RecordOptions{}, Name: "etl", Version: "1", Start: "clean", Result: func(r record) record { return r },
		Steps: map[string]workflow.Step[record]{"clean": workflow.OperationStep(nil, op, func(r record) record { return r }, func(_ record, out record) (workflow.Outcome[record], error) { return workflow.Complete(out), nil })}})
	if err != nil {
		return nil, nil, nil, err
	}
	if err := app.Use("clean-transform", stepharbor.WithComponent(lifecycle.Manage(op))); err != nil {
		return nil, nil, nil, err
	}
	handle, err := stepharbor.Bind(app, p)
	if err != nil {
		return nil, nil, nil, err
	}
	return handle, mem, metrics, nil
}
