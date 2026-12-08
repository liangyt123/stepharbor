package stepharbor_test

import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/workflow"
)

func TestApplicationBatchAndSignal(t *testing.T) {
	testApplicationBatchAndSignal(t, appstorage.SQLite(filepath.Join(t.TempDir(), "batch.db")))
}

func testApplicationBatchAndSignal(t *testing.T, storage stepharbor.Storage) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: storage, RecordCodec: recordcodec.RecordOptions{}})
	must(t, err)
	defer app.Close()
	task, err := stepharbor.BindTask(app, "batch", "1", double)
	must(t, err)
	keys := make(chan string, 1)
	plan, err := workflow.Build(workflow.Spec[int, int]{Codec: recordcodec.RecordOptions{}, Name: "signal", Version: "1", Start: "wait", Result: func(n int) int { return n }, Steps: map[string]workflow.Step[int]{"wait": {Async: &workflow.Async[int]{Timeout: 5 * time.Second, Start: func(ctx context.Context, _ workflow.StepContext, _ int, key string) error {
		select {
		case keys <- key:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}, OnEvent: func(_ context.Context, _ workflow.StepContext, n int, data []byte) (workflow.Outcome[int], error) {
		if string(data) != "ready" {
			return workflow.Outcome[int]{}, errors.New("wrong callback")
		}
		return workflow.Complete(n), nil
	}, OnTimeout: func(_ context.Context, _ workflow.StepContext, _ int) (workflow.Outcome[int], error) {
		return workflow.Outcome[int]{}, errors.New("callback timed out")
	}}}}})
	must(t, err)
	callback, err := stepharbor.Bind(app, plan)
	must(t, err)
	must(t, app.Start(ctx))
	must(t, task.SubmitBatch(ctx, []stepharbor.Submission[int]{{ID: "a", Input: 21}, {ID: "b", Input: 10}}))
	for id, want := range map[string]int{"a": 42, "b": 20} {
		got, err := task.Await(ctx, id)
		must(t, err)
		if got != want {
			t.Fatal(got)
		}
	}
	if err := task.SubmitBatch(ctx, []stepharbor.Submission[int]{{ID: "new", Input: 1}, {ID: "a", Input: 1}}); err == nil {
		t.Fatal("duplicate batch accepted")
	}
	if _, err := task.Status(ctx, "new"); !errors.Is(err, queue.ErrJobNotFound) {
		t.Fatal(err)
	}
	must(t, callback.Submit(ctx, "external", 42))
	var key string
	select {
	case key = <-keys:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := callback.Signal(ctx, "external", "join:internal", nil); err == nil {
		t.Fatal("reserved key accepted")
	}
	must(t, callback.Signal(ctx, "external", key, []byte("ready")))
	must(t, callback.Signal(ctx, "external", key, []byte("ready")))
	got, err := callback.Await(ctx, "external")
	must(t, err)
	if got != 42 {
		t.Fatal(got)
	}
}
