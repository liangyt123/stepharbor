package stepharbor_test

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"stepharbor"
	"stepharbor/src/lifecycle"
	"stepharbor/src/middleware"
	"stepharbor/src/queue"
	"stepharbor/src/worker"
)

func TestExtensionMiddlewareOrder(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var mu sync.Mutex
	var order []string
	var calls atomic.Int32
	record := func(s string) {
		mu.Lock()
		defer mu.Unlock()
		order = append(order, s)
	}
	mark := func(name string) worker.Middleware {
		return func(next worker.Handler) worker.Handler {
			return func(ctx context.Context, job queue.Job) (queue.Transition, error) {
				record(name + ":before")
				defer record(name + ":after")
				return next(ctx, job)
			}
		}
	}
	cfg := stepharbor.Config{
		Storage:    stepharbor.SQLite(filepath.Join(t.TempDir(), "middleware.db")),
		Middleware: []worker.Middleware{mark("global")},
		ConfigureWorker: func(info stepharbor.WorkerInfo, cfg *worker.Config) error {
			if info.Name != "retry" || info.Role != stepharbor.StandaloneWorker {
				return errors.New("unexpected worker identity")
			}
			cfg.Concurrency = 1
			cfg.Recovery.BaseDelay = 10 * time.Millisecond
			cfg.Middleware = []worker.Middleware{mark("local")}
			return nil
		},
	}
	got, err := stepharbor.RunTask(ctx, cfg, "retry", "1", "job", 21, func(_ context.Context, n int) (int, error) {
		if calls.Add(1) == 1 {
			return 0, errors.New("transient")
		}
		return n * 2, nil
	})
	must(t, err)
	want := []string{"global:before", "local:before", "local:after", "global:after", "global:before", "local:before", "local:after", "global:after"}
	if got != 42 || calls.Load() != 2 || !reflect.DeepEqual(order, want) {
		t.Fatalf("result=%d calls=%d order=%v", got, calls.Load(), order)
	}
}

func TestExtensionAuthorization(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var calls, denied atomic.Int32
	cfg := stepharbor.Config{
		Storage: stepharbor.SQLite(filepath.Join(t.TempDir(), "denial.db")),
		Middleware: []worker.Middleware{middleware.Authorize(func(context.Context, queue.Job) bool {
			denied.Add(1)
			return false
		})},
	}
	_, err := stepharbor.RunTask(ctx, cfg, "denial", "1", "job", 1, func(context.Context, int) (int, error) {
		calls.Add(1)
		return 0, nil
	})
	if !errors.Is(err, queue.ErrJobFailed) || calls.Load() != 0 || denied.Load() != 1 {
		t.Fatalf("denial: %v calls=%d denied=%d", err, calls.Load(), denied.Load())
	}
}

func TestExtensionStartupRollback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var order []string
	sentinel := errors.New("startup failure")
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQLite(filepath.Join(t.TempDir(), "lifecycle.db"))})
	must(t, err)
	defer app.Close()
	for _, name := range []string{"first", "second"} {
		must(t, app.Use(name, func(context.Context) (lifecycle.Runner, func(), error) {
			order = append(order, "open:"+name)
			return func(ctx context.Context) error {
				<-ctx.Done()
				return nil
			}, func() { order = append(order, "close:"+name) }, nil
		}))
	}
	must(t, app.Use("fail", func(context.Context) (lifecycle.Runner, func(), error) {
		return nil, nil, sentinel
	}))
	_, err = stepharbor.BindTask(app, "double", "1", double)
	must(t, err)
	if err := app.Start(ctx); !errors.Is(err, sentinel) {
		t.Fatalf("start: %v", err)
	}
	if err := app.Close(); !errors.Is(err, sentinel) {
		t.Fatalf("close: %v", err)
	}
	want := []string{"open:first", "open:second", "close:second", "close:first"}
	if !reflect.DeepEqual(order, want) {
		t.Fatal(order)
	}
}

func TestExtensionIncompleteStorage(t *testing.T) {
	sentinel := errors.New("close failure")
	var closed atomic.Int32
	storage := stepharbor.CustomStorage(func(context.Context) (stepharbor.StorageAdapter, error) {
		return stepharbor.StorageAdapter{Close: func() error {
			closed.Add(1)
			return sentinel
		}}, nil
	})
	app, err := stepharbor.Open(context.Background(), stepharbor.Config{Storage: storage})
	if app != nil || !errors.Is(err, sentinel) || closed.Load() != 1 {
		t.Fatalf("app=%v error=%v closed=%d", app, err, closed.Load())
	}
}
