package batch

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestRunFlushesFullAndClosedQueue(t *testing.T) {
	queue := make(chan int, 5)
	for i := 0; i < 5; i++ {
		queue <- i
	}
	close(queue)
	var sizes []int
	var got []int
	Run(context.Background(), queue, Options{MaxSize: 3, MaxWait: time.Hour}, func(items []int) {
		sizes = append(sizes, len(items))
		got = append(got, items...)
	})
	if len(sizes) != 2 || sizes[0] != 3 || sizes[1] != 2 {
		t.Fatalf("batch sizes: %v", sizes)
	}
	for i, value := range got {
		if i != value {
			t.Fatalf("order: %v", got)
		}
	}
}

func TestRunFlushesPartialOnTimer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	queue := make(chan int, 1)
	queue <- 7
	got := make(chan int, 1)
	go Run(ctx, queue, Options{MaxSize: 16, MaxWait: time.Millisecond}, func(items []int) {
		got <- items[0]
	})
	select {
	case n := <-got:
		if n != 7 {
			t.Fatal(n)
		}
	case <-ctx.Done():
		t.Fatal("partial batch not flushed")
	}
}

func TestTryCallFullAndCancelled(t *testing.T) {
	queue := make(chan int, 1)
	queue <- 1
	reply := make(chan int, 1)
	_, err := TryCall(context.Background(), context.Background(), queue, 2, reply, func() error { return ErrBusy })
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("busy: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = Call(ctx, queue, 2, reply)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

func TestProcessorConcurrentResults(t *testing.T) {
	p, err := OpenProcessor(context.Background(), ProcessorConfig{Capacity: 16, Options: Options{MaxSize: 8, MaxWait: time.Millisecond}}, func(_ context.Context, values []int) Outcome[int] {
		out := make([]Result[int], len(values))
		for i, v := range values {
			out[i].Value = v * 2
		}
		return Outcome[int]{Results: out}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		p.Close()
		<-p.Done()
	}()
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(value int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			got, err := p.Submit(ctx, value)
			if err != nil || got != value*2 {
				t.Errorf("value %d: %d %v", value, got, err)
			}
		}(i)
	}
	wg.Wait()
}

func TestProcessorResultCountAndClose(t *testing.T) {
	p, err := OpenProcessor(context.Background(), ProcessorConfig{Capacity: 1, Options: Options{MaxSize: 1}}, func(_ context.Context, _ []int) Outcome[int] {
		return Outcome[int]{}
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := p.Submit(ctx, 1); !errors.Is(err, ErrResultCount) {
		t.Fatalf("wrong cardinality: %v", err)
	}
	p.Close()
	<-p.Done()
	if _, err := p.TrySubmit(ctx, 2); !errors.Is(err, context.Canceled) {
		t.Fatalf("closed processor: %v", err)
	}
}

func BenchmarkRunFullBatch(b *testing.B) {
	ctx := context.Background()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		q := make(chan int, 16)
		for j := 0; j < 16; j++ {
			q <- j
		}
		close(q)
		total := 0
		Run(ctx, q, Options{MaxSize: 16, MaxWait: time.Millisecond}, func(items []int) {
			total += len(items)
		})
		if total != 16 {
			b.Fatalf("processed %d items, want 16", total)
		}
	}
}

func TestRunReusesTimerAcrossPartialBatches(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	queue := make(chan int, 1)
	got := make(chan int, 1)
	go Run(ctx, queue, Options{MaxSize: 16, MaxWait: time.Millisecond}, func(items []int) {
		got <- items[0]
	})
	for i := 0; i < 5; i++ {
		queue <- i
		select {
		case n := <-got:
			if n != i {
				t.Fatalf("got %d, want %d", n, i)
			}
		case <-ctx.Done():
			t.Fatal("partial batch not flushed after timer reset")
		}
	}
}

func TestRunSingleItemDoesNotWait(t *testing.T) {
	queue := make(chan int, 1)
	queue <- 1
	close(queue)
	var got int
	Run(context.Background(), queue, Options{MaxSize: 1, MaxWait: time.Hour}, func(items []int) {
		got = items[0]
	})
	if got != 1 {
		t.Fatal(got)
	}
}

func TestMeasuredBatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var m Metrics
	queue := make(chan chan int, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		Run(ctx, queue, Options{MaxSize: 1, Metrics: &m}, func(items []chan int) {
			items[0] <- 7
		})
	}()
	reply := make(chan int, 1)
	got, err := CallMeasured(ctx, queue, reply, reply, &m)
	close(queue)
	<-done
	if err != nil || got != 7 || m.Submitted.Load() != 1 || m.Replies.Load() != 1 ||
		m.Batches.Load() != 1 || m.Items.Load() != 1 {
		t.Fatalf("unexpected measured result %d %v", got, err)
	}
	cancel()
	if _, err := CallMeasured(ctx, queue, reply, reply, &m); !errors.Is(err, context.Canceled) || m.Cancelled.Load() != 1 {
		t.Fatal("missing cancellation accounting")
	}
}

func TestProcessorRepliesBeforeAfterReplyReturns(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	cleanupStarted := make(chan struct{})
	cleanupDone := make(chan struct{})
	var metrics Metrics
	p, err := OpenProcessor(ctx, (ProcessorConfig{Options: Options{Metrics: &metrics}}).WithDefaults(), func(_ context.Context, values []int) Outcome[int] {
		return Outcome[int]{
			Results: []Result[int]{{Value: values[0] * 2}},
			AfterReply: func() {
				close(cleanupStarted)
				<-cleanupDone
			},
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		close(cleanupDone)
		p.Close()
		<-p.Done()
	}()
	parked := false
	got, err := p.SubmitWhile(ctx, 21, func(fn func() error) error {
		parked = true
		defer func() { parked = false }()
		return fn()
	})
	if err != nil || parked || got != 42 || metrics.Replies.Load() != 1 {
		t.Fatalf("reply: %d parked=%v replies=%d err=%v", got, parked, metrics.Replies.Load(), err)
	}
	select {
	case <-cleanupStarted:
	case <-ctx.Done():
		t.Fatal("post-reply cleanup did not start")
	}
}

func TestRunZeroWaitNaturalDrain(t *testing.T) {
	queue := make(chan int, 5)
	for i := 0; i < 5; i++ {
		queue <- i
	}
	close(queue)
	var sizes []int
	var values []int
	Run(context.Background(), queue, Options{MaxSize: 3}, func(items []int) {
		sizes = append(sizes, len(items))
		values = append(values, items...)
	})
	if len(sizes) != 2 || sizes[0] != 3 || sizes[1] != 2 {
		t.Fatalf("natural batches: %v", sizes)
	}
	for i, value := range values {
		if value != i {
			t.Fatalf("order: %v", values)
		}
	}
}
