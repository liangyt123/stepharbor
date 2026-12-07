package cache

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestResourceLifecycle(t *testing.T) {
	ctx := context.Background()
	var loads, releases atomic.Int32
	c := NewResource(func(v int) { releases.Add(1) })
	load := func(context.Context) (int, error) { return int(loads.Add(1)), nil }
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := c.Load(ctx, load); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if loads.Load() != 1 {
		t.Fatal("duplicate load")
	}
	started, finish, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		hit, err := c.Use(ctx, func(v int) error {
			close(started)
			<-finish
			if releases.Load() != 0 {
				t.Error("closed during use")
			}
			return nil
		})
		if !hit || err != nil {
			t.Errorf("use: %v %v", hit, err)
		}
	}()
	<-started
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if err := c.Delete(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("delete while borrowed: %v", err)
	}
	if releases.Load() != 0 {
		t.Fatal("released active value")
	}
	close(finish)
	<-done
	if err := c.Delete(ctx); err != nil {
		t.Fatal(err)
	}
	if hit, err := c.Use(ctx, func(int) error { t.Fatal("stale value"); return nil }); hit || err != nil {
		t.Fatalf("miss: %v %v", hit, err)
	}
	if err := c.Load(ctx, load); err != nil {
		t.Fatal(err)
	}
	c.Close()
	c.Close()
	if loads.Load() != 2 || releases.Load() != 2 {
		t.Fatalf("loads %d releases %d", loads.Load(), releases.Load())
	}
	if err := c.Load(ctx, load); !errors.Is(err, ErrResourceClosed) {
		t.Fatalf("load after close: %v", err)
	}
}

func TestResourceFailedAndCancelledLoad(t *testing.T) {
	ctx := context.Background()
	released := 0
	c := NewResource(func(int) { released++ })
	defer c.Close()
	sentinel := errors.New("load failed")
	if err := c.Load(ctx, func(context.Context) (int, error) { return 0, sentinel }); !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	if err := c.Load(cancelled, func(context.Context) (int, error) { cancel(); return 1, nil }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if released != 1 {
		t.Fatal("cancelled successful load leaked")
	}
	if hit, err := c.Use(ctx, func(int) error { t.Fatal("failed resource cached"); return nil }); hit || err != nil {
		t.Fatalf("miss: %v %v", hit, err)
	}
}
