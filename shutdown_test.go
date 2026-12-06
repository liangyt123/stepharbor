package stepharbor_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"stepharbor"
	"stepharbor/src/queue"
)

func TestShutdownDrainsClaimedTask(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cfg := stepharbor.Config{Storage: stepharbor.SQLite(filepath.Join(t.TempDir(), "drain.db")), Workers: 1}
	app, err := stepharbor.Open(ctx, cfg)
	must(t, err)
	defer app.Close()
	entered := make(chan struct{})
	release := make(chan struct{})
	h, err := stepharbor.BindTask(app, "drain", "1", func(ctx context.Context, n int) (int, error) {
		if n == 21 {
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
	restored, err := stepharbor.BindTask(reopened, "drain", "1", double)
	must(t, err)
	must(t, reopened.Start(ctx))
	result, err := restored.Await(ctx, "first")
	must(t, err)
	if result != 42 {
		t.Fatal(result)
	}
	status, err := restored.Status(ctx, "first")
	must(t, err)
	if status.State != queue.JobDone || status.Attempt != 1 {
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
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQLite(filepath.Join(t.TempDir(), "deadline.db")), Workers: 1})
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
