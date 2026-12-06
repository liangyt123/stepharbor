// Package main wires the Postmatch v2 demo application.
// Assemble a content-matching service with external model calls and asynchronous review.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	gormmysql "gorm.io/driver/mysql"
	gormpostgres "gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	ristrettostore "stepharbor/src/cache/ristretto"
	"stepharbor/src/engine"
	"stepharbor/src/httpkit"
	"stepharbor/src/lifecycle"
	"stepharbor/src/metrics"
	"stepharbor/src/operation"
	"stepharbor/src/queue"
	gormqueue "stepharbor/src/queue/gorm"
	"stepharbor/src/recovery"
	"stepharbor/src/scheduler"
	"stepharbor/src/worker"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Select local simulated providers or a configured external deployment.
	demo := os.Getenv("POSTMATCH_DEMO") == "1"
	// Choose storage for business records and workflow checkpoints.
	db, err := openDB(demo)
	if err != nil {
		return err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	defer sqlDB.Close()
	if err := db.AutoMigrate(&post{}, &interaction{}, &personaRow{}, &memoryRow{}); err != nil {
		return err
	}
	if demo {
		sqlDB.SetMaxOpenConns(1)
		if err := seedDemo(db, envInt("MEMORY_VERSION", 1)); err != nil {
			return err
		}
	}
	// Keep queue tables distinct from business tables.
	store := gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: "postmatch_v2_jobs", Events: "postmatch_v2_events", Results: "postmatch_v2_results"}}
	if err := store.EnsureTables(ctx); err != nil {
		return err
	}

	// Translate existing checkpoints before starting the renamed workflow.
	if err := db.WithContext(ctx).Table(store.Tables.Jobs).
		Where("kind = ? AND version = ? AND state <> ?", "postmatch.recall", "v1", "done").
		Update("kind", "postmatch.match").Error; err != nil {
		return fmt.Errorf("rename Postmatch checkpoint: %w", err)
	}

	address := env("HTTP_ADDR", "127.0.0.1:8080")
	callbackURL := env("CALLBACK_URL", "http://"+address+"/internal/moderation/callback")
	callbackToken := env("CALLBACK_TOKEN", "demo-callback-token")
	understandURL := env("UNDERSTAND_URL", "http://127.0.0.1:8081")
	decideURL := env("DECIDE_URL", "http://127.0.0.1:8082")
	reviewURL := env("REVIEW_URL", "http://127.0.0.1:8083")
	workers, claimBatch := envInt("WORKERS", 12), envInt("CLAIM_BATCH", 12)
	if demo {
		providers := newDemoProviders(callbackURL, callbackToken)
		defer providers.Close()
		understandURL, decideURL, reviewURL = providers.URL, providers.URL, providers.URL
		workers, claimBatch = 1, 1
	}
	// Share bounded CPU, network, database and live execution resources.
	engineApp := engine.New(engine.Config{Resources: scheduler.ResourceConfig{CPUSlots: 8, NetworkSlots: 32, DatabaseSlots: 8, LiveSlots: 40}})
	newClient := func(url string) (*httpkit.JSONClient, error) {
		return engineApp.NewJSONClient(httpkit.JSONConfig{BaseURL: url, Timeout: 3 * time.Second, MaxResponseBytes: 1 << 20})
	}
	understandClient, err := newClient(understandURL)
	if err != nil {
		return err
	}
	defer understandClient.Close()
	decideClient, err := newClient(decideURL)
	if err != nil {
		return err
	}
	defer decideClient.Close()
	reviewClient, err := newClient(reviewURL)
	if err != nil {
		return err
	}
	defer reviewClient.Close()
	stageMetrics := map[string]*metrics.Duration{"understand": {}, "decide": {}, "worker": {}}
	// Define the external understanding operation and observe its duration.
	understandOp, err := httpkit.JSONOperation[state, understanding](understandClient, "understanding", "/understand", 4*time.Second, metrics.ObserveOperation(stageMetrics["understand"]))
	if err != nil {
		return err
	}
	// Define the external persona decision operation.
	decideOp, err := httpkit.JSONOperation[state, []decision](decideClient, "persona-decision", "/decide", 4*time.Second, metrics.ObserveOperation(stageMetrics["decide"]))
	if err != nil {
		return err
	}
	// Cache immutable, versioned memory vectors; absent rows are negative entries.
	memoryCache, err := ristrettostore.NewScopedLoader(time.Minute, sqlMemoryLoader{db: db}.GetMany,
		ristrettostore.Config[ristrettostore.ScopedKey[int, string], [][]float32]{
			Key: func(k ristrettostore.ScopedKey[int, string]) string {
				return fmt.Sprintf("%d:%s", k.Scope, k.Key)
			},
			Cost: func(v [][]float32) int64 {
				cost := int64(1)
				for _, vector := range v {
					cost += int64(len(vector)) * 4
				}
				return cost
			},
			HardTTL: 5 * time.Minute, MaxCost: 32 << 20, NumCounters: 20000, BufferItems: 64,
		}, ristrettostore.WithMissingZero(), ristrettostore.WithLoadResource(operation.DatabasePolicy()))
	if err != nil {
		return err
	}
	defer memoryCache.Close()
	// Compose domain retrieval, memory loading, model operations and moderation.
	plan, err := buildWorkflow(sqlPeopleSource{db: db}, memoryCache, reviewStarter(reviewClient, callbackURL, callbackToken), envInt("MEMORY_VERSION", 1), understandOp, decideOp)
	if err != nil {
		return err
	}
	// Expose business endpoints and callback handling.
	router := newRouter(db, store, plan, engineApp, stageMetrics)
	// Register managed operations, durable workers and the HTTP service together.
	if err := engineApp.Use(
		engine.WithManaged("memory-cache", memoryCache),
		engine.WithManaged("understanding", understandOp),
		engine.WithManaged("persona-decision", decideOp),
		engine.WithWorkflow("postmatch-worker", plan, store, store, worker.Config{
			Concurrency: workers, ClaimBatch: claimBatch, Lease: 30 * time.Second,
			Timeout: 25 * time.Second, Poll: 100 * time.Millisecond,
			Recovery: recovery.Policy{MaxAttempts: 5, BaseDelay: time.Second, MaxDelay: time.Minute, Permanent: permanentError},
			Observe:  metrics.ObserveWorker(stageMetrics["worker"]), OnError: func(err error) { log.Print(err) },
		}),
		engine.WithComponent("http-api", func(context.Context) (lifecycle.Runner, func(), error) {
			return func(ctx context.Context) error {
				return httpkit.Serve(ctx, address, router)
			}, nil, nil
		}),
	); err != nil {
		return err
	}
	log.Printf("postmatch listening on %s; workflow graph: %s/workflow", address, address)
	return engineApp.Run(ctx)
}
func openDB(demo bool) (*gorm.DB, error) {
	if demo {
		return gorm.Open(sqlite.Open(env("DEMO_DB", "postmatch.db")+"?_busy_timeout=5000"), &gorm.Config{
			Logger: logger.Default.LogMode(logger.Silent),
		})
	}
	driver, dsn := env("DB_DRIVER", "postgres"), os.Getenv("DB_DSN")
	if dsn == "" {
		if driver == "mysql" {
			dsn = "postmatch:local-only@tcp(127.0.0.1:3306)/postmatch?parseTime=true"
		} else {
			dsn = "postgres://postmatch:local-only@127.0.0.1:5432/postmatch?sslmode=disable"
		}
	}
	var dialector gorm.Dialector
	if driver == "postgres" {
		dialector = gormpostgres.Open(dsn)
	} else if driver == "mysql" {
		dialector = gormmysql.Open(dsn)
	} else {
		return nil, fmt.Errorf("unsupported DB_DRIVER %q (use postgres or mysql)", driver)
	}
	return gorm.Open(dialector, &gorm.Config{})
}
func permanentError(err error) bool {
	var httpErr *httpkit.StatusError
	return errors.As(err, &httpErr) && httpErr.Permanent()
}

func env(k, fallback string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return fallback
}
func envInt(k string, fallback int) int {
	var n int
	if _, err := fmt.Sscan(os.Getenv(k), &n); err != nil || n < 1 {
		return fallback
	}
	return n
}
