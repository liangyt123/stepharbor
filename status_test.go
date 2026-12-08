package stepharbor_test

import recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestApplicationStatusRetry(t *testing.T) {
	testApplicationStatusRetry(t, appstorage.SQLite(filepath.Join(t.TempDir(), "status.db")))
}

func testApplicationStatusRetry(t *testing.T, storage stepharbor.Storage) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: storage, RecordCodec: recordcodec.RecordOptions{}})
	must(t, err)
	defer app.Close()
	var repaired atomic.Bool
	task, err := stepharbor.BindTask(app, "repair", "1", func(_ context.Context, n int) (int, error) {
		if !repaired.Load() {
			return 0, errors.New("provider unavailable")
		}
		return n * 2, nil
	})
	must(t, err)
	must(t, app.Start(ctx))
	if _, err := task.Status(ctx, "missing"); !errors.Is(err, queue.ErrJobNotFound) {
		t.Fatal(err)
	}
	if _, err := task.Await(ctx, "missing"); !errors.Is(err, queue.ErrJobNotFound) {
		t.Fatal(err)
	}
	if _, err := task.Run(ctx, "job", 21); !errors.Is(err, queue.ErrJobFailed) {
		t.Fatal(err)
	}
	s, err := task.Status(ctx, "job")
	must(t, err)
	if s.State != queue.JobFailed || s.Attempt != 3 || s.ReplayCount != 0 || !strings.Contains(s.LastError, "provider unavailable") {
		t.Fatal(s)
	}
	repaired.Store(true)
	must(t, task.Retry(ctx, "job"))
	result, err := task.Await(ctx, "job")
	must(t, err)
	if result != 42 {
		t.Fatal(result)
	}
	s, err = task.Status(ctx, "job")
	must(t, err)
	if s.State != queue.JobDone || s.ReplayCount != 1 || s.LastError != "" {
		t.Fatal(s)
	}
	if err := task.Retry(ctx, "job"); !errors.Is(err, queue.ErrJobNotFailed) {
		t.Fatal(err)
	}
}
