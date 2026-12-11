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
	"github.com/liangyt123/stepharbor/src/worker"
	"github.com/liangyt123/stepharbor/src/workflow"
)

func TestCallbackSurvivesApplicationRestart(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cfg := stepharbor.Config{Storage: appstorage.SQLite(filepath.Join(t.TempDir(), "restart.db")), Workers: 1, ConfigureWorker: func(_ stepharbor.WorkerInfo, cfg *worker.Config) error {
		cfg.Lease = 2 * time.Second
		cfg.Timeout = time.Second
		return nil
	}, RecordCodec: recordcodec.RecordOptions{}}
	keys := make(chan string, 8)
	var completed atomic.Int32
	plan, err := workflow.Flow(recordcodec.RecordOptions{}, "approval", "1", func(n int) int { return n },
		workflow.Await("approval", workflow.Async[int]{
			Timeout: time.Minute,
			Start: func(ctx context.Context, _ workflow.StepContext, _ int, key string) error {
				select {
				case keys <- key:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			},
			OnEvent: func(_ context.Context, _ workflow.StepContext, n int, payload []byte) (workflow.Outcome[int], error) {
				switch string(payload) {
				case "approved":
					completed.Add(1)
					return workflow.GoTo(n, "apply"), nil
				case "rejected":
					return workflow.GoTo(n, "decline"), nil
				default:
					return workflow.Outcome[int]{}, errors.New("unexpected approval")
				}
			},
			OnTimeout: func(context.Context, workflow.StepContext, int) (workflow.Outcome[int], error) {
				return workflow.Outcome[int]{}, errors.New("approval expired")
			},
		}).To("apply", "decline"),
		workflow.Transform("apply", func(_ context.Context, n int) (int, error) { return n * 2, nil }).To(),
		workflow.Transform("decline", func(context.Context, int) (int, error) { return 0, nil }),
	)
	must(t, err)
	app, err := stepharbor.Open(ctx, cfg)
	must(t, err)
	defer app.Close()
	h, err := stepharbor.Bind(app, plan)
	must(t, err)
	must(t, app.Start(ctx))
	must(t, h.Submit(ctx, "job", 21))
	var key string
	select {
	case key = <-keys:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	waitCtx, stop := context.WithCancel(ctx)
	stop()
	if _, err := h.Await(waitCtx, "job"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	must(t, h.Submit(ctx, "decline-after-restart", 21))
	var declineKey string
	for declineKey == "" {
		select {
		case candidate := <-keys:
			if candidate != key {
				declineKey = candidate
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	// The inbox must survive shutdown even if the worker has not consumed it.
	must(t, h.Signal(ctx, "job", key, []byte("approved")))
	must(t, app.Close())
	reopened, err := stepharbor.Open(ctx, cfg)
	must(t, err)
	defer reopened.Close()
	restored, err := stepharbor.Bind(reopened, plan)
	must(t, err)
	if restored.JobID("job") != h.JobID("job") {
		t.Fatal("job identity changed across restart")
	}
	must(t, reopened.Start(ctx))
	must(t, restored.Signal(ctx, "decline-after-restart", declineKey, []byte("rejected")))
	declined, err := restored.Await(ctx, "decline-after-restart")
	must(t, err)
	if declined != 0 {
		t.Fatalf("decline after restart: got %d, want 0", declined)
	}
	got, err := restored.Await(ctx, "job")
	must(t, err)
	if got != 42 {
		t.Fatal(got)
	}
	must(t, reopened.Close())
	// A handler attempt can be repeated before its commit. The durable result
	// must nevertheless remain stable and no further attempt occurs after close.
	if completed.Load() < 1 {
		t.Fatal("approval handler did not run")
	}
}
