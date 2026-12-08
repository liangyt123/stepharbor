package batch_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/batch"
)

func TestOpenProcessorOverloadAndShutdownContract(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	cfg := batch.DefaultProcessorConfig()
	cfg.Capacity, cfg.MaxSize, cfg.MaxWait = 0, 1, 0
	var metrics batch.Metrics
	cfg.Metrics = &metrics
	started := make(chan struct{})
	handle := func(ctx context.Context, _ []int) batch.Outcome[int] {
		close(started)
		<-ctx.Done()
		return batch.Outcome[int]{Results: []batch.Result[int]{{Err: ctx.Err()}}}
	}
	invalid := cfg
	invalid.MaxSize = -1
	if p, err := batch.OpenProcessor(ctx, invalid, handle); p != nil || !errors.Is(err, batch.ErrConfig) {
		t.Fatalf("invalid configuration: processor=%v err=%v", p, err)
	}
	p, err := batch.OpenProcessor(ctx, cfg, handle)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { p.Close(); <-p.Done() }()
	result := make(chan error, 1)
	go func() {
		_, err := p.Submit(ctx, 1)
		result <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("request was not started")
	}
	if _, err := p.TrySubmit(ctx, 2); !errors.Is(err, batch.ErrBusy) {
		t.Fatalf("overload: %v", err)
	}
	p.Close()
	<-p.Done()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("waiting request after shutdown: %v", err)
	}
	if metrics.Submitted.Load() != 1 {
		t.Fatalf("submitted metric: %d", metrics.Submitted.Load())
	}
}

func TestParallelProcessorRunsTwoBatches(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	entered := make(chan int, 2)
	release := make(chan struct{})
	p, err := batch.OpenProcessor(ctx, (batch.ProcessorConfig{Workers: 2, Capacity: 2, Options: batch.Options{MaxSize: 1}}).WithDefaults(), func(ctx context.Context, items []int) batch.Outcome[int] {
		entered <- items[0]
		select {
		case <-release:
		case <-ctx.Done():
		}
		return batch.Outcome[int]{Results: []batch.Result[int]{{Value: items[0]}}}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		p.Close()
		<-p.Done()
	}()
	results := make(chan int, 2)
	for _, n := range []int{1, 2} {
		go func(n int) {
			value, err := p.Submit(ctx, n)
			if err != nil {
				results <- -1
				return
			}
			results <- value
		}(n)
	}
	for i := 0; i < 2; i++ {
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("batches did not execute concurrently")
		}
	}
	close(release)
	if a, b := <-results, <-results; a+b != 3 || a == b {
		t.Fatalf("unexpected replies: %d %d", a, b)
	}
}
