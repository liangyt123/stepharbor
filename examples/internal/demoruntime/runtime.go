// Package demoruntime provides local database and worker assembly for
// examples that intentionally demonstrate the low-level APIs.
package demoruntime

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"stepharbor/src/orchestration"
	"stepharbor/src/queue"
	gormqueue "stepharbor/src/queue/gorm"
	"stepharbor/src/worker"
	"stepharbor/src/workflow"
)

type Runtime struct {
	Base gormqueue.Store
	Join *orchestration.SQL
}

// OpenSQLite opens a demo-owned connection without initializing a queue.
// Close it only after all workers and borrowed applications have stopped.
func OpenSQLite(path string) (*gorm.DB, func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, nil, err
	}
	db, err := gorm.Open(sqlite.Open(path+"?_busy_timeout=5000&_journal_mode=WAL"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return nil, nil, err
	}
	conn, err := db.DB()
	if err != nil {
		return nil, nil, err
	}
	conn.SetMaxOpenConns(1)
	return db, func() { _ = conn.Close() }, nil
}

// Open uses a fresh database per invocation. The caller owns dir and its
// retention. Close the workers before closing the database.
func Open(ctx context.Context, dir string) (*Runtime, func(), error) {
	db, closeDB, err := OpenSQLite(filepath.Join(dir, "workflow.db"))
	if err != nil {
		return nil, nil, err
	}
	base := gormqueue.Store{DB: db, Wakeup: &queue.Wakeup{}}
	join, err := orchestration.NewSQL(base, "demo")
	if err == nil {
		err = join.EnsureTables(ctx)
	}
	if err != nil {
		closeDB()
		return nil, nil, err
	}
	return &Runtime{Base: base, Join: join}, closeDB, nil
}

func Config(n int) worker.Config {
	return worker.Config{Concurrency: n, Poll: 10 * time.Millisecond, OnError: func(err error) { log.Print(err) }}
}

// Start delegates scheduling to Worker.Run and joins on shutdown.
func Start(ctx context.Context, workers ...*worker.Worker) func() {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	for _, w := range workers {
		wg.Add(1)
		go func(w *worker.Worker) {
			defer wg.Done()
			w.Run(ctx)
		}(w)
	}
	return func() {
		cancel()
		wg.Wait()
	}
}

func Submit[S, R any](ctx context.Context, r *Runtime, plan *workflow.Plan[S, R], id string, state S) error {
	return r.Base.Transact(ctx, func(tx queue.Transaction) error {
		return plan.Enqueue(ctx, r.Base, tx, id, "demo", state, time.Now())
	})
}

// Run executes an ordinary typed parent plan and a join-aware child plan.
// No alternative dispatcher, polling loop, or workflow state is introduced.
func Run[S, R, C, V any](ctx context.Context, r *Runtime, parent *workflow.Plan[S, R], child *workflow.Plan[C, V], id string, state S, concurrency int) (R, error) {
	var zero R
	pw, err := parent.NewWorker(r.Base, r.Base, Config(1))
	if err != nil {
		return zero, err
	}
	cw, err := child.NewWorker(r.Join.ChildStore(), r.Base, Config(concurrency))
	if err != nil {
		return zero, err
	}
	if err := Submit(ctx, r, parent, id, state); err != nil {
		return zero, err
	}
	stop := Start(ctx, pw, cw)
	defer stop()
	return parent.AwaitResult(ctx, r.Base, id, 0)
}
