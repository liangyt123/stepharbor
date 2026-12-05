// Streaming ETL combines bounded admission, typed batching and durable
// result checkpoints. Source and sink are deterministic test fixtures.
package etl

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"stepharbor/examples/internal/exampletest"
	"stepharbor/internal/scenariotest"
	"stepharbor/src/batch"
	"stepharbor/src/operation"
	"stepharbor/src/resource"
	"stepharbor/src/workflow"
)

type record struct {
	ID    int
	Raw   string
	Value int
	Valid bool
}

func TestStreamingETLScenario(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	f := exampletest.Open(t, ctx, "sqlite", "stream_etl")
	mem, err := resource.NewBudget(8 * 1024)
	exampletest.Must(t, err)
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
	exampletest.Must(t, err)
	exampletest.Must(t, op.Start(ctx))
	defer op.Close()
	p, err := workflow.Build(workflow.Spec[record, record]{Name: "etl", Version: "1", Start: "clean", Result: func(r record) record { return r },
		Steps: map[string]workflow.Step[record]{"clean": workflow.OperationStep(nil, op, func(r record) record { return r }, func(_ record, out record) (workflow.Outcome[record], error) { return workflow.Complete(out), nil })}})
	exampletest.Must(t, err)
	w, err := p.NewWorker(f.Base, f.Base, exampletest.Config(t, 8))
	exampletest.Must(t, err)
	stop := exampletest.Start(t, ctx, w)
	defer stop()
	total, valid, sum := 0, 0, 0
	start := time.Now()
	// Keep one worker service alive across three load phases. A fixed
	// outstanding window bounds source admission even when the sink is slow.
	for _, size := range []int{16, scenariotest.Size(96, 512), 16} {
		phaseStart := time.Now()
		for offset := 0; offset < size; {
			count := min(16, size-offset)
			for j := 0; j < count; j++ {
				id := total + j
				raw := fmt.Sprintf(" %d ", id)
				if id%7 == 0 {
					raw = "invalid"
				}
				exampletest.Submit(t, ctx, f.Base, p, fmt.Sprint(id), record{ID: id, Raw: raw})
			}
			for j := 0; j < count; j++ {
				id := total + j
				r := exampletest.Await(t, ctx, f.Base, p, fmt.Sprint(id))
				if r.ID != id || r.Raw != "" || r.Valid != (id%7 != 0) {
					t.Fatal(r)
				}
				if r.Valid {
					if r.Value != id*2 {
						t.Fatal(r)
					}
					valid++
					sum += r.Value
				}
			}
			total += count
			offset += count
		}
		t.Logf("ETL_PHASE records=%d elapsed=%s", size, time.Since(phaseStart))
	}
	wantValid, wantSum := 0, 0
	for i := 0; i < total; i++ {
		if i%7 != 0 {
			wantValid++
			wantSum += i * 2
		}
	}
	if valid != wantValid || sum != wantSum {
		t.Fatal(valid, sum)
	}
	if used, _ := mem.Stats(); used != 0 {
		t.Fatal("memory permit leaked", used)
	}
	if metrics.Items.Load() != int64(total) || metrics.Batches.Load() < 1 {
		t.Fatal("batch accounting mismatch")
	}
	t.Logf("SCENARIO_REPORT scenario=streaming-etl records=%d valid=%d batches=%d elapsed=%s", total, valid, metrics.Batches.Load(), time.Since(start))
}
func TestETLBackpressure(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	p := batch.New(ctx, 0, batch.Options{MaxSize: 1}, func(ctx context.Context, items []int) []batch.Result[int] {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return []batch.Result[int]{{Value: items[0]}}
	})
	defer func() { p.Close(); <-p.Done() }()
	done := make(chan error, 1)
	go func() { _, err := p.Submit(ctx, 1); done <- err }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := p.TrySubmit(ctx, 2); !errors.Is(err, batch.ErrBusy) {
		t.Fatal("expected backpressure", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
