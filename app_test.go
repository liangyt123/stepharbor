package stepharbor_test

import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/search"
	"github.com/liangyt123/stepharbor/src/workflow"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func double(_ context.Context, n int) (int, error) { return n * 2, nil }

func TestApplicationLifecycle(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	path := filepath.Join(t.TempDir(), "app.db")
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: appstorage.SQLite(path), Workers: 2, RecordCodec: recordcodec.RecordOptions{}})
	must(t, err)
	defer app.Close()
	if err := app.Start(ctx); err == nil {
		t.Fatal("empty app started")
	}
	task, err := stepharbor.BindTask(app, "double", "1", double)
	must(t, err)
	other, err := stepharbor.BindTask(app, "double", "2", double)
	must(t, err)
	if task.JobID("one") == other.JobID("one") {
		t.Fatal("versions collide")
	}
	if _, err := stepharbor.BindTask(app, "double", "1", double); err == nil {
		t.Fatal("duplicate bind accepted")
	}
	if err := task.Submit(ctx, "one", 21); !errors.Is(err, stepharbor.ErrNotRunning) {
		t.Fatal(err)
	}
	must(t, app.Start(ctx))
	if _, err := stepharbor.BindTask(app, "late", "1", double); err == nil {
		t.Fatal("registration after start accepted")
	}
	got, err := task.Run(ctx, "one", 21)
	must(t, err)
	if got != 42 {
		t.Fatal(got)
	}
	if err := task.Submit(ctx, "one", 100); err == nil {
		t.Fatal("duplicate submission accepted")
	}
	// Concurrent close must be safe even when a handle call races with it.
	waited := make(chan error, 1)
	go func() { _, err := task.Await(context.Background(), "missing"); waited <- err }()
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := app.Close(); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	select {
	case err := <-waited:
		if err == nil {
			t.Fatal("wait survived shutdown")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// Persisted results survive an application restart with the same identity.
	reopened, err := stepharbor.Open(ctx, stepharbor.Config{Storage: appstorage.SQLite(path), RecordCodec: recordcodec.RecordOptions{}})
	must(t, err)
	defer reopened.Close()
	restored, err := stepharbor.BindTask(reopened, "double", "1", double)
	must(t, err)
	must(t, reopened.Start(ctx))
	got, err = restored.Await(ctx, "one")
	must(t, err)
	if got != 42 {
		t.Fatal(got)
	}
}

func TestApplicationSearch(t *testing.T) {
	testApplicationSearch(t, appstorage.SQLite(filepath.Join(t.TempDir(), "search.db")))
}

func testApplicationSearch(t *testing.T, storage stepharbor.Storage) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: storage, Workers: 2, RecordCodec: recordcodec.RecordOptions{}})
	must(t, err)
	defer app.Close()
	child, err := workflow.Build(workflow.Spec[int, int]{Codec: recordcodec.RecordOptions{}, Name: "evaluate", Version: "1", Start: "score", Result: func(n int) int { return n * n }, Steps: map[string]workflow.Step[int]{"score": {Run: func(_ context.Context, _ workflow.StepContext, n int) (workflow.Outcome[int], error) {
		return workflow.Complete(n), nil
	}}}})
	must(t, err)
	type state struct {
		Total int
		Done  bool
	}
	strategy := search.Strategy[state, int, int]{Generate: func(context.Context, state, int) ([]int, error) { return []int{2, 3}, nil }, Update: func(_ context.Context, s state, rows []search.Evaluation[int, int]) (state, error) {
		for _, r := range rows {
			if r.Failed || r.Cancelled {
				return s, errors.New("evaluation failed")
			}
			s.Total += r.Value
		}
		s.Done = true
		return s, nil
	}, Stop: func(s state) bool { return s.Done }}
	limits := search.Limits{MaxRounds: 1, MaxPerRound: 2, MaxCandidates: 2, RoundTimeout: 5 * time.Second}
	h, err := stepharbor.BindSearch(app, "search", "1", limits, strategy, child)
	must(t, err)
	if _, err := stepharbor.Bind(app, child); err == nil {
		t.Fatal("join child could be rebound to base store")
	}
	must(t, app.Start(ctx))
	if err := h.Retry(ctx, "test"); !errors.Is(err, stepharbor.ErrReplayUnsupported) {
		t.Fatal(err)
	}
	got, err := h.Run(ctx, "test", state{})
	must(t, err)
	if got.Status != search.Converged || got.Data.Total != 13 || got.Issued != 2 {
		t.Fatal(got)
	}
	s, err := h.Status(ctx, "test")
	must(t, err)
	if s.State != queue.JobDone || s.ID != h.JobID("test") {
		t.Fatal(s)
	}
}
