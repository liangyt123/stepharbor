// Serve recommendation and matching endpoints with durable room-join sessions.
package main

import (
	"context"
	"errors"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/libtnb/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/engine"
	"github.com/liangyt123/stepharbor/src/httpkit"
	"github.com/liangyt123/stepharbor/src/lifecycle"
	"github.com/liangyt123/stepharbor/src/worker"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type application struct {
	db          *gorm.DB
	store       gormqueue.Store
	plan        *workflow.Plan[joinState, string]
	joinTimeout time.Duration
}

func openApp(ctx context.Context, path string, joinTimeout time.Duration) (*application, func() error, error) {
	// Open the SQLite database used by room records and workflow state.
	db, err := gorm.Open(sqlite.Open(path+"?_pragma=busy_timeout(5000)"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return nil, nil, err
	}
	conn, err := db.DB()
	if err != nil {
		return nil, nil, err
	}
	conn.SetMaxOpenConns(1)
	// Assemble domain storage and the durable join timeout.
	app := &application{db: db, store: gormqueue.Store{DB: db}, joinTimeout: joinTimeout}
	if err := app.setup(ctx); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	return app, conn.Close, nil
}

func (a *application) newWorker() (*worker.Worker, error) {
	// Create a worker over the persisted room-session plan.
	return a.plan.NewWorker(a.store, a.store, roomWorkerConfig())
}

func roomWorkerConfig() worker.Config {
	return worker.Config{Poll: 40 * time.Millisecond, OnError: func(err error) { log.Print(err) }}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	path := os.Getenv("VOICE_ROOM_DB")
	if path == "" {
		path = "voice-room.db"
	}
	a, closeDB, err := openApp(ctx, path, 30*time.Second)
	if err != nil {
		return err
	}
	defer closeDB()
	// Start a background worker alongside the HTTP application.
	app := engine.New(engine.Config{})
	const addr = "127.0.0.1:8091"
	if err := app.Use(
		engine.WithWorkflow("room-worker", a.plan, a.store, a.store, roomWorkerConfig()),
		engine.WithComponent("http-api", func(context.Context) (lifecycle.Runner, func(), error) {
			return func(ctx context.Context) error {
				log.Printf("voice room listening on http://%s", addr)
				return httpkit.Serve(ctx, addr, a.routes())
			}, nil, nil
		}),
	); err != nil {
		return err
	}
	err = app.Run(ctx)
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
