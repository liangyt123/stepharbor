package main

import (
	"context"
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
