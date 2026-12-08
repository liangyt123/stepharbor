package main

import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/examples/internal/exampletest"
	"github.com/liangyt123/stepharbor/internal/scenariotest"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/batch"
)

func TestStreamingETLScenario(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	f := exampletest.Open(t, ctx, "sqlite", "stream_etl")
	result, err := runETL(ctx, appstorage.SQL(f.Base.(gormqueue.Store), "stream_etl"), []int{16, scenariotest.Size(96, 512), 16}, func(n int, elapsed time.Duration) {
		t.Logf("ETL_PHASE records=%d elapsed=%s", n, elapsed)
	})
	exampletest.Must(t, err)
	wantValid, wantSum := 0, 0
	for i := 0; i < result.Total; i++ {
		if i%7 != 0 {
			wantValid++
			wantSum += i * 2
		}
	}
	if result.Total != 32+scenariotest.Size(96, 512) || result.Valid != wantValid || result.Sum != wantSum || result.Batches < 1 {
		t.Fatal(result)
	}
	t.Logf("SCENARIO_REPORT scenario=streaming-etl records=%d valid=%d batches=%d elapsed=%s", result.Total, result.Valid, result.Batches, result.Elapsed)
}

func TestETLBackpressure(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	p, err := batch.OpenProcessor(ctx, batch.ProcessorConfig{Options: batch.Options{MaxSize: 1}}, func(ctx context.Context, items []int) batch.Outcome[int] {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return batch.Outcome[int]{Results: []batch.Result[int]{{Value: items[0]}}}
	})
	if err != nil {
		t.Fatal(err)
	}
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
