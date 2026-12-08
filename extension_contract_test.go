package stepharbor_test

import recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"errors"
	storagejoin "github.com/liangyt123/stepharbor/plugins/storage/orchestration"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/lifecycle"
	"github.com/liangyt123/stepharbor/src/middleware"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/worker"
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
		Storage:    appstorage.SQLite(filepath.Join(t.TempDir(), "middleware.db")),
		Middleware: []worker.Middleware{mark("global")},
		ConfigureWorker: func(info stepharbor.WorkerInfo, cfg *worker.Config) error {
			if info.Name != "retry" || info.Role != stepharbor.StandaloneWorker {
				return errors.New("unexpected worker identity")
			}
			cfg.Concurrency = 1
			cfg.Recovery.BaseDelay = 10 * time.Millisecond
			cfg.Middleware = []worker.Middleware{mark("local")}
			return nil
		}, RecordCodec: recordcodec.RecordOptions{},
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
		Storage: appstorage.SQLite(filepath.Join(t.TempDir(), "denial.db")),
		Middleware: []worker.Middleware{middleware.Authorize(func(context.Context, queue.Job) bool {
			denied.Add(1)
			return false
		})}, RecordCodec: recordcodec.RecordOptions{},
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
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: appstorage.SQLite(filepath.Join(t.TempDir(), "lifecycle.db")), RecordCodec: recordcodec.RecordOptions{}})
	must(t, err)
	defer app.Close()
	for _, name := range []string{"first", "second"} {
		must(t, app.Use(name, stepharbor.WithComponent(func(context.Context) (lifecycle.Runner, func(), error) {
			order = append(order, "open:"+name)
			return func(ctx context.Context) error {
				<-ctx.Done()
				return nil
			}, func() { order = append(order, "close:"+name) }, nil
		})))
	}
	must(t, app.Use("fail", stepharbor.WithComponent(func(context.Context) (lifecycle.Runner, func(), error) {
		return nil, nil, sentinel
	})))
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
	app, err := stepharbor.Open(context.Background(), stepharbor.Config{Storage: storage, RecordCodec: recordcodec.RecordOptions{}})
	if app != nil || !errors.Is(err, sentinel) || closed.Load() != 1 {
		t.Fatalf("app=%v error=%v closed=%d", app, err, closed.Load())
	}
}

func TestExtensionStorageRoundTrip(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	path := filepath.Join(t.TempDir(), "custom.db")
	var closed atomic.Int32
	storage := stepharbor.CustomStorage(func(ctx context.Context) (stepharbor.StorageAdapter, error) {
		db, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
		if err != nil {
			return stepharbor.StorageAdapter{}, err
		}
		conn, err := db.DB()
		if err != nil {
			return stepharbor.StorageAdapter{}, err
		}
		conn.SetMaxOpenConns(1)
		base := gormqueue.Store{DB: db, Wakeup: &queue.Wakeup{}}
		join, err := storagejoin.NewSQL(base, "custom")
		if err != nil {
			_ = conn.Close()
			return stepharbor.StorageAdapter{}, err
		}
		if err := join.EnsureTables(ctx); err != nil {
			_ = conn.Close()
			return stepharbor.StorageAdapter{}, err
		}
		return stepharbor.StorageAdapter{
			Base:  base,
			Child: join.ChildStore(),
			Join:  join,
			Tree:  join,
			Close: func() error {
				closed.Add(1)
				return conn.Close()
			},
		}, nil
	})
	cfg := stepharbor.Config{Storage: storage, RecordCodec: recordcodec.RecordOptions{}}
	got, err := stepharbor.RunTask(ctx, cfg, "double", "1", "persisted", 21, double)
	must(t, err)
	if got != 42 || closed.Load() != 1 {
		t.Fatalf("result=%d closed=%d", got, closed.Load())
	}
	app, err := stepharbor.Open(ctx, cfg)
	must(t, err)
	defer app.Close()
	handle, err := stepharbor.BindTask(app, "double", "1", double)
	must(t, err)
	must(t, app.Start(ctx))
	got, err = handle.Await(ctx, "persisted")
	must(t, err)
	if got != 42 {
		t.Fatal(got)
	}
	must(t, app.Close())
	must(t, app.Close())
	if closed.Load() != 2 {
		t.Fatal(closed.Load())
	}
}

func TestUnifiedRegistrationValidatesPoliciesAndIdentity(t *testing.T) {
	ctx := context.Background()
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: appstorage.SQLite(filepath.Join(t.TempDir(), "registration.db")), RecordCodec: recordcodec.RecordOptions{}})
	must(t, err)
	defer app.Close()
	ordinary := func(context.Context) (lifecycle.Runner, func(), error) {
		return func(ctx context.Context) error { <-ctx.Done(); return nil }, nil, nil
	}
	draining := func(context.Context, <-chan struct{}) (lifecycle.Runner, func(), error) { return ordinary(ctx) }
	for _, option := range []stepharbor.ComponentOption{
		{}, stepharbor.WithComponent(nil), stepharbor.WithDrain(stepharbor.DrainPhase(99), draining),
		stepharbor.WithDrain(stepharbor.DrainIngress, nil), stepharbor.WithDrain(0, draining),
	} {
		if err := app.Use("same", option); err == nil {
			t.Fatal("invalid registration accepted")
		}
	}
	must(t, app.Use("same", stepharbor.WithComponent(ordinary)))
	if err := app.Use("same", stepharbor.WithDrain(stepharbor.DrainDependency, draining)); err == nil {
		t.Fatal("duplicate identity across lifecycle policies accepted")
	}
}
