// Assemble a content-matching service with external model calls and asynchronous review.
package main

import operation "github.com/liangyt123/stepharbor/src/operation"

import (
	"context"
	"errors"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	cacheplugin "github.com/liangyt123/stepharbor/plugins/cache/vectors"
	metrics "github.com/liangyt123/stepharbor/plugins/observability/prometheus"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/engine"
	"github.com/liangyt123/stepharbor/src/httpkit"
	"github.com/liangyt123/stepharbor/src/lifecycle"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/recovery"
	"github.com/liangyt123/stepharbor/src/scheduler"
	"github.com/liangyt123/stepharbor/src/worker"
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

	if err := migrateCheckpoints(ctx, db, store); err != nil {
		return err
	}

	cfg := loadConfig(demo)
	if demo {
		providers := newDemoProviders(cfg.callbackURL, cfg.callbackToken)
		defer providers.Close()
		cfg.understandURL, cfg.decideURL, cfg.reviewURL = providers.URL, providers.URL, providers.URL
	}

	// Share bounded CPU, network, database and live execution resources.
	engineApp := engine.New(engine.Config{Resources: scheduler.ResourceConfig{CPUSlots: 8, NetworkSlots: 32, DatabaseSlots: 8, LiveSlots: 40}})
	newClient := func(url string) (*httpkit.JSONClient, error) {
		return engineApp.NewJSONClient(httpkit.JSONConfig{BaseURL: url, Timeout: 3 * time.Second, MaxResponseBytes: 1 << 20})
	}
	understandClient, err := newClient(cfg.understandURL)
	if err != nil {
		return err
	}
	defer understandClient.Close()
	decideClient, err := newClient(cfg.decideURL)
	if err != nil {
		return err
	}
	defer decideClient.Close()
	reviewClient, err := newClient(cfg.reviewURL)
	if err != nil {
		return err
	}
	defer reviewClient.Close()
	stageMetrics := map[string]*metrics.Duration{"understand": {}, "decide": {}, "worker": {}}
	// Define the external understanding operation and observe its duration.
	understandOp, err := httpkit.JSONOperation[state, understanding](understandClient, "understanding", "/understand", operation.Policy[state, understanding](4*time.Second, metrics.ObserveOperation(stageMetrics["understand"])))
	if err != nil {
		return err
	}
	// Define the external persona decision operation.
	decideOp, err := httpkit.JSONOperation[state, []decision](decideClient, "persona-decision", "/decide", operation.Policy[state, []decision](4*time.Second, metrics.ObserveOperation(stageMetrics["decide"])))
	if err != nil {
		return err
	}
	// Cache versioned memory vectors using the reusable cache plugin.
	memoryCache, err := cacheplugin.VersionedVectors(engineApp.Resources(), 32<<20, sqlMemoryLoader{db: db}.GetMany)
	if err != nil {
		return err
	}
	defer memoryCache.Close()
	// Compose domain retrieval, memory loading, model operations and moderation.
	plan, err := buildWorkflow(sqlPeopleSource{db: db}, memoryCache, reviewStarter(reviewClient, cfg.callbackURL, cfg.callbackToken), cfg.memoryVersion, understandOp, decideOp)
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
			Concurrency: cfg.workers, Lease: 30 * time.Second,
			Timeout: 25 * time.Second, Poll: 100 * time.Millisecond,
			Recovery: recovery.Policy{MaxAttempts: 5, BaseDelay: time.Second, MaxDelay: time.Minute, Permanent: permanentError},
			Observe:  metrics.ObserveWorker(stageMetrics["worker"]), OnError: func(err error) { log.Print(err) }, Scheduling: worker.SchedulingPolicy{ClaimBatch: cfg.claimBatch},
		}),
		engine.WithComponent("http-api", func(context.Context) (lifecycle.Runner, func(), error) {
			return func(ctx context.Context) error {
				return httpkit.Serve(ctx, cfg.address, router)
			}, nil, nil
		}),
	); err != nil {
		return err
	}
	log.Printf("postmatch listening on %s; workflow graph: %s/workflow", cfg.address, cfg.address)
	return engineApp.Run(ctx)
}

func permanentError(err error) bool {
	var httpErr *httpkit.StatusError
	return errors.As(err, &httpErr) && httpErr.Permanent()
}
