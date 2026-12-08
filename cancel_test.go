package stepharbor_test

import recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestApplicationCancel(t *testing.T) {
	testApplicationCancel(t, appstorage.SQLite(filepath.Join(t.TempDir(), "cancel.db")))
}

func testApplicationCancel(t *testing.T, storage stepharbor.Storage) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: storage, Workers: 1, RecordCodec: recordcodec.RecordOptions{}})
	must(t, err)
	defer app.Close()
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	task, err := stepharbor.BindTask(app, "cancel", "1", func(ctx context.Context, n int) (int, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-release:
			return n * 2, nil
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	})
	must(t, err)
	must(t, app.Start(ctx))
	defer close(release)
	must(t, task.Submit(ctx, "running", 21))
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	must(t, task.Submit(ctx, "queued", 10))
	must(t, task.Cancel(ctx, "queued", "operator cancelled"))
	must(t, task.Cancel(ctx, "running", "operator cancelled"))
	must(t, task.Cancel(ctx, "running", "duplicate cancellation"))
	for _, id := range []string{"running", "queued"} {
		if _, err := task.Await(ctx, id); !errors.Is(err, queue.ErrJobCancelled) {
			t.Fatal(err)
		}
		s, err := task.Status(ctx, id)
		must(t, err)
		if s.State != queue.JobCancelled || s.LastError != "operator cancelled" {
			t.Fatal(s)
		}
		if err := task.Retry(ctx, id); !errors.Is(err, queue.ErrJobNotFailed) {
			t.Fatal(err)
		}
	}
	if err := task.Cancel(ctx, "missing", "operator cancelled"); !errors.Is(err, queue.ErrJobNotFound) {
		t.Fatal(err)
	}
}
