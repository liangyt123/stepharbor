package scheduler

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestLanesIsolationAndCancel(t *testing.T) {
	l := NewLanes(map[string]int{"lane-a": 1, "lane-b": 1})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	entered, done := make(chan struct{}), make(chan error, 1)
	go func() {
		done <- l.Do(ctx, "lane-a", func() error {
			close(entered)
			<-ctx.Done()
			return ctx.Err()
		})
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("lane-a never entered")
	}
	if err := l.Do(ctx, "lane-b", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	short, stop := context.WithTimeout(ctx, 10*time.Millisecond)
	defer stop()
	if err := l.Do(short, "lane-a", func() error { return errors.New("over limit") }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unexpected: %v", err)
	}
	cancel()
	<-done
	if s := l.Snapshot("lane-a"); s.InFlight != 0 || s.Calls != 1 || s.Peak != 1 {
		t.Fatalf("leaked lane: %+v", s)
	}
}

func TestPauseDoesNotHoldPermitOrBlockOtherLane(t *testing.T) {
	l := NewLanes(map[int]int{1: 1, 2: 1})
	l.Pause(1, time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := l.Do(ctx, 1, func() error { return errors.New("cooldown bypassed") }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if s := l.Snapshot(1); s.InFlight != 0 || s.Calls != 0 || s.Backpressure != 1 {
		t.Fatalf("cooldown: %+v", s)
	}
	if err := l.Do(context.Background(), 2, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := l.Do(context.Background(), 3, func() error { return nil }); !errors.Is(err, ErrUnknownLane) {
		t.Fatal(err)
	}
}

func TestElasticLaneBorrowsAndReturnsCapacity(t *testing.T) {
	l := NewElasticLanes(3, map[string]int{"a": 1, "b": 2})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	started := make(chan struct{}, 3)
	unblock := make(chan struct{})
	done := make(chan error, 3)
	for i := 0; i < 3; i++ {
		go func() {
			done <- l.Do(ctx, "a", func() error {
				started <- struct{}{}
				select {
				case <-unblock:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			})
		}()
	}
	for i := 0; i < 3; i++ {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("idle capacity was not borrowed")
		}
	}
	if s := l.Snapshot("a"); s.InFlight != 3 || s.Borrowed != 2 {
		t.Fatalf("borrow: %+v", s)
	}
	short, stop := context.WithTimeout(ctx, 10*time.Millisecond)
	defer stop()
	if err := l.Do(short, "b", func() error { return errors.New("global limit exceeded") }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	close(unblock)
	for i := 0; i < 3; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Do(ctx, "b", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if l.Snapshot("a").InFlight != 0 {
		t.Fatal("borrowed capacity leaked")
	}
}
