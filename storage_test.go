package stepharbor_test

import recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/internal/scenariotest"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	redisqueue "github.com/liangyt123/stepharbor/plugins/storage/redis"
	"github.com/liangyt123/stepharbor/src/queue"
)

// The same application search contract is exercised on each borrowed
// adapter. Closing the app must not close the caller's connection.
func TestApplicationBorrowedStorage(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			if backend == "redis" {
				addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
				if addr == "" {
					t.Skip("requires test Redis")
				}
				client := redis.NewClient(&redis.Options{Addr: addr})
				defer client.Close()
				storage := appstorage.Redis(redisqueue.Store{Client: client, Prefix: fmt.Sprintf("app_test_%d", time.Now().UnixNano())})
				testApplicationSearch(t, storage)
				testApplicationStatusRetry(t, storage)
				testApplicationBatchAndSignal(t, storage)
				testApplicationCancel(t, storage)
				must(t, client.Ping(context.Background()).Err())
				return
			}
			const prefix = "application_test"
			names := queue.TableNames{Jobs: prefix + "_jobs", Events: prefix + "_events", Results: prefix + "_results", Outbox: prefix + "_outbox"}
			db := scenariotest.Open(t, backend, names.Jobs, names.Events, names.Results, names.Outbox, prefix+"_groups", prefix+"_children")
			storage := appstorage.SQL(gormqueue.Store{DB: db, Tables: names}, prefix)
			testApplicationSearch(t, storage)
			testApplicationStatusRetry(t, storage)
			testApplicationBatchAndSignal(t, storage)
			testApplicationCancel(t, storage)
			conn, err := db.DB()
			must(t, err)
			must(t, conn.Ping())
		})
	}
}

func TestApplicationMemory(t *testing.T) {
	storage := appstorage.Memory()
	t.Run("search", func(t *testing.T) { testApplicationSearch(t, storage) })
	t.Run("status-retry", func(t *testing.T) { testApplicationStatusRetry(t, storage) })
	t.Run("batch-callback", func(t *testing.T) { testApplicationBatchAndSignal(t, storage) })
	t.Run("cancel", func(t *testing.T) { testApplicationCancel(t, storage) })
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	open := func() (*stepharbor.App, *stepharbor.Handle[int, int]) {
		t.Helper()
		app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: storage, RecordCodec: recordcodec.RecordOptions{}})
		must(t, err)
		t.Cleanup(func() { must(t, app.Close()) })
		task, err := stepharbor.BindTask(app, "memory-task", "1", double)
		must(t, err)
		must(t, app.Start(ctx))
		return app, task
	}
	a, one := open()
	b, two := open()
	for _, h := range []*stepharbor.Handle[int, int]{one, two} {
		got, err := h.Run(ctx, "same", 21)
		must(t, err)
		if got != 42 {
			t.Fatal(got)
		}
	}
	must(t, a.Close())
	got, err := two.Await(ctx, "same")
	must(t, err)
	if got != 42 {
		t.Fatal(got)
	}
	must(t, b.Close())
	_, three := open()
	got, err = three.Run(ctx, "same", 7)
	must(t, err)
	if got != 14 {
		t.Fatal(got)
	}
}
