package cache

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestManagedReaderLifecycle(t *testing.T) {
	ctx := context.Background()
	var loads, releases atomic.Int32
	c := BindReader(ReadPolicy[string, int]{
		Release: func(int) { releases.Add(1) },
		Load:    func(context.Context, string) (int, error) { return int(loads.Add(1)), nil },
	})
	defer c.Close()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := c.Load(ctx, "key"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if loads.Load() != 1 {
		t.Fatal("duplicate load")
	}
	started, finish, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-finish:
		default:
			close(finish)
		}
	}()
	go func() {
		defer close(done)
		hit, err := c.Use(ctx, "key", func(v int) error {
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
	if err := c.Delete(short, "key"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("delete while borrowed: %v", err)
	}
	if releases.Load() != 0 {
		t.Fatal("released active value")
	}
	close(finish)
	<-done
	if err := c.Delete(ctx, "key"); err != nil {
		t.Fatal(err)
	}
	if hit, err := c.Use(ctx, "key", func(int) error { t.Fatal("stale value"); return nil }); hit || err != nil {
		t.Fatalf("miss: %v %v", hit, err)
	}
	if err := c.Load(ctx, "key"); err != nil {
		t.Fatal(err)
	}
	c.Close()
	c.Close()
	if loads.Load() != 2 || releases.Load() != 2 {
		t.Fatalf("loads %d releases %d", loads.Load(), releases.Load())
	}
	if err := c.Load(ctx, "key"); !errors.Is(err, ErrResourceClosed) {
		t.Fatalf("load after close: %v", err)
	}
}

func TestManagedReaderFailedAndCancelledLoad(t *testing.T) {
	ctx := context.Background()
	released := 0
	sentinel := errors.New("load failed")
	cancelled, cancel := context.WithCancel(ctx)
	defer cancel()
	c := BindReader(ReadPolicy[string, int]{
		Release: func(int) { released++ },
		Load: func(_ context.Context, key string) (int, error) {
			if key == "fail" {
				return 0, sentinel
			}
			cancel()
			return 1, nil
		},
	})
	defer c.Close()
	if err := c.Load(ctx, "fail"); !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
	if err := c.Load(cancelled, "key"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if released != 1 {
		t.Fatal("cancelled successful load leaked")
	}
	if hit, err := c.Use(ctx, "key", func(int) error { t.Fatal("failed resource cached"); return nil }); hit || err != nil {
		t.Fatalf("miss: %v %v", hit, err)
	}
}

func TestManagedReaderKeyAndOwnership(t *testing.T) {
	ctx := context.Background()
	var released []string
	loads := 0
	c := BindReader(ReadPolicy[string, string]{
		Release: func(v string) { released = append(released, v) },
		Load: func(_ context.Context, key string) (string, error) {
			loads++
			return key, nil
		},
	})
	defer c.Close()
	if err := c.Load(ctx, "first"); err != nil {
		t.Fatal(err)
	}
	if v, err := c.Get(ctx, "first"); err == nil || v != "" {
		t.Fatal("unprotected resource escaped")
	}
	if err := c.Delete(ctx, "other"); err != nil || len(released) != 0 {
		t.Fatal("wrong key deleted")
	}
	if err := c.Load(ctx, "second"); err == nil || loads != 1 {
		t.Fatal("second live resource admitted")
	}
	if hit, err := c.Use(ctx, "first", func(v string) error {
		if v != "first" {
			t.Fatal(v)
		}
		return nil
	}); !hit || err != nil || len(released) != 0 {
		t.Fatal("refused load discarded old value")
	}
	if err := c.Delete(ctx, "first"); err != nil || len(released) != 1 || released[0] != "first" {
		t.Fatalf("delete: %v %v", err, released)
	}
	if err := c.Load(ctx, "second"); err != nil || loads != 2 {
		t.Fatalf("replacement: %v %d", err, loads)
	}
	if hit, err := c.Use(ctx, "first", func(string) error { t.Fatal("stale key"); return nil }); hit || err != nil {
		t.Fatal("stale key present")
	}
	c.Close()
	if len(released) != 2 || released[1] != "second" {
		t.Fatal(released)
	}
	if _, err := c.Use(ctx, "second", func(string) error { return nil }); !errors.Is(err, ErrResourceClosed) {
		t.Fatalf("use after close: %v", err)
	}
}

func TestManagedReaderRejectsExternalStore(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("invalid policy accepted")
		}
	}()
	BindReader(ReadPolicy[int, int]{
		Release: func(int) {},
		Load:    func(context.Context, int) (int, error) { return 0, nil },
		Lookup:  func(context.Context, int) (int, bool) { return 0, true },
	})
}

func TestValueReaderPolicyAndFastHit(t *testing.T) {
	ctx := context.Background()
	present := true
	loads := 0
	reader := BindReader(ReadPolicy[string, int]{
		Lookup: func(context.Context, string) (int, bool) { return 42, present },
		Load:   func(context.Context, string) (int, error) { loads++; return 42, nil },
		Fill:   func(context.Context, string, int) { present = true },
		Delete: func(context.Context, string) error { present = false; return nil },
	})
	if reader.owned != nil {
		t.Fatal("ordinary reader allocated ownership state")
	}
	if allocs := testing.AllocsPerRun(100, func() { _, _ = reader.Get(ctx, "key") }); allocs != 0 {
		t.Fatalf("fast hit allocations: %v", allocs)
	}
	if err := reader.Delete(ctx, "key"); err != nil {
		t.Fatal(err)
	}
	if hit, err := reader.Use(ctx, "key", func(int) error { t.Fatal("unexpected hit"); return nil }); hit || err != nil || loads != 0 {
		t.Fatal("Use loaded on miss")
	}
	if err := reader.Load(ctx, "key"); err != nil || !present || loads != 1 {
		t.Fatal("read-through failed")
	}
	reader.Close()
	if v, err := reader.Get(ctx, "key"); v != 42 || err != nil {
		t.Fatal("ordinary close changed storage ownership")
	}
}
