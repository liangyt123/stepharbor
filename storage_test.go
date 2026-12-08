package stepharbor_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/internal/scenariotest"
	"github.com/liangyt123/stepharbor/src/queue"
	gormqueue "github.com/liangyt123/stepharbor/src/queue/gorm"
	redisqueue "github.com/liangyt123/stepharbor/src/queue/redis"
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
				storage := stepharbor.Redis(redisqueue.Store{Client: client, Prefix: fmt.Sprintf("app_test_%d", time.Now().UnixNano())})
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
			storage := stepharbor.SQL(gormqueue.Store{DB: db, Tables: names}, prefix)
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
