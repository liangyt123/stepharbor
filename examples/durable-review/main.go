// Demonstrate a durable human-approval wait across separate processes.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/libtnb/sqlite"
	"github.com/redis/go-redis/v9"
	gormdb "gorm.io/gorm"
	"gorm.io/gorm/logger"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	redisqueue "github.com/liangyt123/stepharbor/plugins/storage/redis"
	"github.com/liangyt123/stepharbor/src/engine"
	"github.com/liangyt123/stepharbor/src/httpkit"
	"github.com/liangyt123/stepharbor/src/lifecycle"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/worker"
	"github.com/liangyt123/stepharbor/src/workflow"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	args := os.Args[1:]
	if len(args) == 0 || len(args) > 2 || (args[0] == "serve" && len(args) != 1) ||
		((args[0] == "enqueue" || args[0] == "result") && len(args) != 2) {
		return errors.New("usage: durable-review serve | enqueue ID | result ID")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Open a persistent backend shared by the server and CLI commands.
	store, closeStore, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer closeStore()

	// Describe an asynchronous step with start, event and timeout handlers.
	plan, err := workflow.Flow(recordcodec.RecordOptions{}, "review", "1", func(s string) string { return s },
		workflow.Await("review", workflow.Async[string]{
			Timeout: 2 * time.Minute,
			Start: func(_ context.Context, step workflow.StepContext, _ string, key string) error {
				// Expose the callback key needed to deliver the approval decision.
				log.Printf("review requested for %s, callback key %s", step.JobID, key)
				return nil
			},
			OnEvent: func(_ context.Context, _ workflow.StepContext, _ string, payload []byte) (workflow.Outcome[string], error) {
				// Decode the external approval event and choose a terminal result.
				var event struct{ Approved bool }
				if err := json.Unmarshal(payload, &event); err != nil {
					return workflow.Outcome[string]{}, err
				}
				if event.Approved {
					return workflow.Complete("approved"), nil
				}
				return workflow.Complete("rejected"), nil
			},
			OnTimeout: func(context.Context, workflow.StepContext, string) (workflow.Outcome[string], error) {
				// Finish explicitly if approval does not arrive before the deadline.
				return workflow.Complete("timed out"), nil
			},
		}),
	)
	if err != nil {
		return err
	}

	switch args[0] {
	// Persist the review request without waiting for approval.
	case "enqueue":
		return store.Transact(ctx, func(tx queue.Transaction) error {
			return plan.Enqueue(ctx, store, tx, args[1], "demo", "pending", time.Now().UTC())
		})
	// Retrieve the terminal result from storage.
	case "result":
		result, err := plan.LoadResult(ctx, store, args[1])
		if err != nil {
			return err
		}
		fmt.Println(result)
		return nil
	// Run the durable worker and HTTP callback service.
	case "serve":
		mux := http.NewServeMux()
		mux.Handle("/callback", httpkit.EventHandler(store, store, func(r *http.Request) bool {
			return r.Header.Get("X-Callback-Token") == "local-demo"
		}))
		app := engine.New(engine.Config{})
		if err := app.Use(
			engine.WithWorkflow("review-worker", plan, store, store, worker.Config{
				Concurrency: 1, Poll: 100 * time.Millisecond,
				OnError: func(err error) { log.Print(err) }, Scheduling: worker.SchedulingPolicy{ClaimBatch: 1},
			}),
			engine.WithComponent("callback-api", func(context.Context) (lifecycle.Runner, func(), error) {
				return func(ctx context.Context) error {
					return httpkit.Serve(ctx, "127.0.0.1:8090", mux)
				}, nil, nil
			}),
		); err != nil {
			return err
		}
		return app.Run(ctx)
	default:
		return errors.New("usage: durable-review serve | enqueue ID | result ID")
	}
}

type reviewStore interface {
	queue.Store
	queue.Events
	queue.ResultReader
}

func openStore(ctx context.Context) (reviewStore, func() error, error) {
	switch backend := os.Getenv("REVIEW_STORE"); backend {
	case "", "sqlite":
		db, err := gormdb.Open(sqlite.Open("review.db?_pragma=busy_timeout(5000)"), &gormdb.Config{
			Logger: logger.Default.LogMode(logger.Silent),
		})
		if err != nil {
			return nil, nil, err
		}
		sqlDB, err := db.DB()
		if err != nil {
			return nil, nil, err
		}
		sqlDB.SetMaxOpenConns(1)
		store := gormqueue.Store{DB: db}
		if err := store.EnsureTables(ctx); err != nil {
			_ = sqlDB.Close()
			return nil, nil, err
		}
		return store, sqlDB.Close, nil
	case "redis":
		addr := os.Getenv("REDIS_URL")
		if addr == "" {
			addr = "redis://127.0.0.1:6379/0"
		}
		options, err := redis.ParseURL(addr)
		if err != nil {
			return nil, nil, err
		}
		client := redis.NewClient(options)
		if err := client.Ping(ctx).Err(); err != nil {
			_ = client.Close()
			return nil, nil, err
		}
		prefix := os.Getenv("REVIEW_REDIS_PREFIX")
		if prefix == "" {
			prefix = "durable-review"
		}
		return redisqueue.Store{Client: client, Prefix: prefix}, client.Close, nil
	default:
		return nil, nil, fmt.Errorf("unknown REVIEW_STORE %q", backend)
	}
}
