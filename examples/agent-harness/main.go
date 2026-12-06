// Run a durable mock agent with bounded turns, tool receipts, and human approval.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"stepharbor/src/engine"
	"stepharbor/src/queue"
	gormqueue "stepharbor/src/queue/gorm"
	"stepharbor/src/worker"
)

type agentStore interface {
	queue.Store
	queue.Events
	queue.ResultReader
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
func run() error {
	// Separate worker serving, task submission, approval delivery, and result retrieval.
	args := os.Args[1:]
	if len(args) == 0 {
		return errors.New("usage: serve | enqueue ID TASK | approve ID KEY yes/no | result ID")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	path := os.Getenv("AGENT_DB")
	if path == "" {
		path = "agent.db"
	}
	db, err := gorm.Open(sqlite.Open(path+"?_busy_timeout=5000&_journal_mode=WAL"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return err
	}
	conn, err := db.DB()
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetMaxOpenConns(1)
	store := gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: "agent_jobs", Events: "agent_events", Results: "agent_results"}}
	if err := store.EnsureTables(ctx); err != nil {
		return err
	}
	if err := db.AutoMigrate(&toolReceipt{}); err != nil {
		return err
	}
	// Provide the mock model, SQL-backed tool and approval notification callback.
	plan, err := buildHarness(MockModel{}, SQLTool{db}, func(_ context.Context, id, key string, a Action) error {
		log.Printf("approval requested: id=%s key=%s action=%s input=%q", id, key, a.Kind, a.Input)
		return nil
	}, 10*time.Minute)
	if err != nil {
		return err
	}
	switch {
	// Start workers; persisted jobs survive the serving process.
	case args[0] == "serve" && len(args) == 1:
		app := engine.New(engine.Config{})
		if err := app.Use(engine.WithWorkflow("agent", plan, store, store, worker.Config{Concurrency: 4, Performance: worker.Throughput, Poll: 20 * time.Millisecond, OnError: func(err error) { log.Print(err) }})); err != nil {
			return err
		}
		return app.Run(ctx)
	// Persist the initial agent state and its turn budget.
	case args[0] == "enqueue" && len(args) == 3:
		return store.Transact(ctx, func(tx queue.Transaction) error {
			return plan.Enqueue(ctx, store, tx, args[1], "local", AgentState{Task: args[2], MaxTurns: 8}, time.Now())
		})
	// Deliver a decision using the callback key issued for the waiting job.
	case args[0] == "approve" && len(args) == 4 && (args[3] == "yes" || args[3] == "no"):
		payload, _ := json.Marshal(map[string]bool{"approved": args[3] == "yes"})
		return store.Transact(ctx, func(tx queue.Transaction) error { return store.EmitEvent(ctx, tx, args[1], args[2], payload) })
	// Read the persisted final result without executing the agent again.
	case args[0] == "result" && len(args) == 2:
		result, err := plan.LoadResult(ctx, store, args[1])
		if err != nil {
			return err
		}
		out, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(out))
		return nil
	default:
		return errors.New("usage: serve | enqueue ID TASK | approve ID KEY yes/no | result ID")
	}
}
