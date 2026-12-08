package stepharbor_test

import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/lifecycle"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/workflow"
)

func TestShutdownDrainsClaimedTask(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cfg := stepharbor.Config{Storage: appstorage.SQLite(filepath.Join(t.TempDir(), "drain.db")), Workers: 1, RecordCodec: recordcodec.RecordOptions{}}
	app, err := stepharbor.Open(ctx, cfg)
	must(t, err)
	defer app.Close()
	entered := make(chan struct{})
	release := make(chan struct{})
	var firstCalls atomic.Int32
	h, err := stepharbor.BindTask(app, "drain", "1", func(ctx context.Context, n int) (int, error) {
		if n == 21 {
			firstCalls.Add(1)
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return 0, ctx.Err()
			}
		}
		return n * 2, nil
	})
	must(t, err)
	must(t, app.Start(ctx))
	must(t, h.Submit(ctx, "first", 21))
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	must(t, h.Submit(ctx, "pending", 7))
	drained := make(chan error, 1)
	go func() { drained <- app.Shutdown(ctx) }()
	// Observe the public admission barrier before releasing the handler.
	for {
		_, err := h.Status(ctx, "first")
		if errors.Is(err, stepharbor.ErrNotRunning) {
			break
		}
		must(t, err)
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(time.Millisecond):
		}
	}
	select {
	case err := <-drained:
		t.Fatalf("shutdown returned before handler finished: %v", err)
	default:
	}
	close(release)
	select {
	case err := <-drained:
		must(t, err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	reopened, err := stepharbor.Open(ctx, cfg)
	must(t, err)
	defer reopened.Close()
	restored, err := stepharbor.BindTask(reopened, "drain", "1", func(ctx context.Context, n int) (int, error) {
		if n == 21 {
			firstCalls.Add(1)
		}
		return double(ctx, n)
	})
	must(t, err)
	must(t, reopened.Start(ctx))
	result, err := restored.Await(ctx, "first")
	must(t, err)
	if result != 42 {
		t.Fatal(result)
	}
	status, err := restored.Status(ctx, "first")
	must(t, err)
	if status.State != queue.JobDone || firstCalls.Load() != 1 {
		t.Fatalf("claimed task was replayed: %+v", status)
	}
	result, err = restored.Await(ctx, "pending")
	must(t, err)
	if result != 14 {
		t.Fatal(result)
	}
}

func TestShutdownDeadlineCancelsHandler(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: appstorage.SQLite(filepath.Join(t.TempDir(), "deadline.db")), Workers: 1, RecordCodec: recordcodec.RecordOptions{}})
	must(t, err)
	defer app.Close()
	entered := make(chan struct{})
	stopped := make(chan struct{})
	h, err := stepharbor.BindTask(app, "deadline", "1", func(ctx context.Context, n int) (int, error) {
		close(entered)
		<-ctx.Done()
		close(stopped)
		return 0, ctx.Err()
	})
	must(t, err)
	must(t, app.Start(ctx))
	must(t, h.Submit(ctx, "job", 1))
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	deadline, stop := context.WithTimeout(ctx, 20*time.Millisecond)
	defer stop()
	if err := app.Shutdown(deadline); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	default:
		t.Fatal("shutdown returned before handler stopped")
	}
}

// Test a committed parent wait, a claimed child and unclaimed siblings.
// Shutdown is not a whole-tree drain: the next runtime must join all
// retained receipts without repeating the child already committed.
func TestShutdownResumesFanOut(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cfg := stepharbor.Config{Storage: appstorage.SQLite(filepath.Join(t.TempDir(), "tree.db")), Workers: 1, RecordCodec: recordcodec.RecordOptions{}}
	type state struct {
		Total int
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	var firstCalls atomic.Int32
	var collected atomic.Int32
	child, err := workflow.Flow(recordcodec.RecordOptions{}, "drain-child", "1", func(n int) int { return n },
		workflow.Transform("square", func(ctx context.Context, n int) (int, error) {
			if n == 1 {
				if firstCalls.Add(1) == 1 {
					close(entered)
				}
				select {
				case <-release:
				case <-ctx.Done():
					return 0, ctx.Err()
				}
			}
			return n * n, nil
		}),
	)
	must(t, err)
	bind := func(app *stepharbor.App) (*stepharbor.Handle[state, stepharbor.FanOutResult[state]], error) {
		return stepharbor.FanOut(app, "drain-tree", "1", 3, time.Minute,
			func(context.Context, state) ([]int, error) { return []int{1, 2, 3}, nil },
			child,
			func(_ context.Context, s state, rows []int) (state, error) {
				collected.Add(1)
				for _, n := range rows {
					s.Total += n
				}
				return s, nil
			},
		)
	}
	app, err := stepharbor.Open(ctx, cfg)
	must(t, err)
	defer app.Close()
	h, err := bind(app)
	must(t, err)
	must(t, app.Start(ctx))
	must(t, h.Submit(ctx, "tree", state{}))
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	status, err := h.Status(ctx, "tree")
	must(t, err)
	if status.WaitKey == "" {
		t.Fatalf("parent has no durable join wait: %+v", status)
	}
	done := make(chan error, 1)
	go func() { done <- app.Shutdown(ctx) }()
	for {
		_, err := h.Status(ctx, "tree")
		if errors.Is(err, stepharbor.ErrNotRunning) {
			break
		}
		must(t, err)
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(time.Millisecond):
		}
	}
	close(release)
	select {
	case err := <-done:
		must(t, err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	reopened, err := stepharbor.Open(ctx, cfg)
	must(t, err)
	defer reopened.Close()
	restored, err := bind(reopened)
	must(t, err)
	must(t, reopened.Start(ctx))
	report, err := restored.Await(ctx, "tree")
	must(t, err)
	if !report.Completed || report.Data.Total != 14 || report.Issued != 3 || firstCalls.Load() != 1 || collected.Load() != 1 {
		t.Fatalf("report=%+v firstCalls=%d collected=%d", report, firstCalls.Load(), collected.Load())
	}
}

func TestDefaultCloseAndContextCancellationDrain(t *testing.T) {
	for _, mode := range []string{"close", "context"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			lifetime, stop := context.WithCancel(ctx)
			defer stop()
			cfg := stepharbor.Config{Storage: appstorage.SQLite(filepath.Join(t.TempDir(), "default.db")), Workers: 1, ShutdownTimeout: 2 * time.Second, RecordCodec: recordcodec.RecordOptions{}}
			app, err := stepharbor.Open(ctx, cfg)
			must(t, err)
			defer app.Abort()
			entered, release := make(chan struct{}), make(chan struct{})
			var calls atomic.Int32
			h, err := stepharbor.BindTask(app, "default-drain", "1", func(ctx context.Context, n int) (int, error) {
				calls.Add(1)
				close(entered)
				select {
				case <-release:
					return n * 2, nil
				case <-ctx.Done():
					return 0, ctx.Err()
				}
			})
			must(t, err)
			must(t, app.Start(lifetime))
			must(t, h.Submit(ctx, "job", 21))
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			done := make(chan error, 1)
			if mode == "context" {
				stop()
			} else {
				go func() { done <- app.Close() }()
			}
			for {
				_, err := h.Status(ctx, "job")
				if errors.Is(err, stepharbor.ErrNotRunning) {
					break
				}
				must(t, err)
				select {
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-time.After(time.Millisecond):
				}
			}
			close(release)
			if mode == "context" {
				must(t, app.Close())
			} else {
				select {
				case err := <-done:
					must(t, err)
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
			reopened, err := stepharbor.Open(ctx, cfg)
			must(t, err)
			defer reopened.Close()
			restored, err := stepharbor.BindTask(reopened, "default-drain", "1", func(_ context.Context, n int) (int, error) {
				calls.Add(1)
				return n * 2, nil
			})
			must(t, err)
			must(t, reopened.Start(ctx))
			got, err := restored.Await(ctx, "job")
			must(t, err)
			if got != 42 || calls.Load() != 1 {
				t.Fatal(got, calls.Load())
			}
		})
	}
}

func TestShutdownComponentOrder(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: appstorage.SQLite(filepath.Join(t.TempDir(), "phases.db")), Workers: 1, RecordCodec: recordcodec.RecordOptions{}})
	must(t, err)
	defer app.Abort()
	ingress, releaseIngress := make(chan struct{}), make(chan struct{})
	dependency := make(chan struct{})
	worker, releaseWorker := make(chan struct{}), make(chan struct{})
	h, err := stepharbor.BindTask(app, "phases", "1", func(ctx context.Context, n int) (int, error) {
		close(worker)
		select {
		case <-releaseWorker:
			return n, nil
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	})
	must(t, err)
	must(t, app.Use("ingress", stepharbor.WithDrain(stepharbor.DrainIngress, func(_ context.Context, drain <-chan struct{}) (lifecycle.Runner, func(), error) {
		return func(ctx context.Context) error {
			select {
			case <-drain:
				close(ingress)
			case <-ctx.Done():
				return ctx.Err()
			}
			select {
			case <-releaseIngress:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}, nil, nil
	})))
	must(t, app.Use("dependency", stepharbor.WithDrain(stepharbor.DrainDependency, func(_ context.Context, drain <-chan struct{}) (lifecycle.Runner, func(), error) {
		return func(ctx context.Context) error {
			select {
			case <-drain:
				close(dependency)
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}, nil, nil
	})))
	must(t, app.Start(ctx))
	done := make(chan error, 1)
	go func() { done <- app.Close() }()
	select {
	case <-ingress:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	must(t, h.Submit(ctx, "accepted", 1))
	select {
	case <-worker:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	close(releaseIngress)
	for {
		_, err := h.Status(ctx, "accepted")
		if errors.Is(err, stepharbor.ErrNotRunning) {
			break
		}
		must(t, err)
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(time.Millisecond):
		}
	}
	select {
	case <-dependency:
		t.Fatal("dependency stopped before worker")
	default:
	}
	close(releaseWorker)
	select {
	case err := <-done:
		must(t, err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case <-dependency:
	default:
		t.Fatal("dependency did not drain")
	}
}
