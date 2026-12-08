// Package exampletest contains disposable integration fixtures, not runtime APIs.
package exampletest

import (
	"context"
	"fmt"
	storagejoin "github.com/liangyt123/stepharbor/plugins/storage/orchestration"
	"os"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	redisqueue "github.com/liangyt123/stepharbor/plugins/storage/redis"
	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/search"
	"github.com/liangyt123/stepharbor/src/worker"
	"github.com/liangyt123/stepharbor/src/workflow"

	"github.com/redis/go-redis/v9"
)

type Store interface {
	queue.Store
	queue.Events
	queue.ResultReader
}
type Fixture struct {
	Base  Store
	Child queue.Store
	Join  orchestration.SpawnBackend
}

func Must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func Open(t *testing.T, ctx context.Context, backend, prefix string) Fixture {
	t.Helper()
	if backend == "redis" {
		addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
		if addr == "" {
			t.Skip("requires Redis")
		}
		client := redis.NewClient(&redis.Options{Addr: addr})
		t.Cleanup(func() { client.Close() })
		base := redisqueue.Store{Client: client, Prefix: fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano()), Wakeup: &queue.Wakeup{}}
		join := redisqueue.JoinStore{Base: base}
		return Fixture{base, join.ChildStore(), join}
	}
	names := queue.TableNames{Jobs: prefix + "_jobs", Events: prefix + "_events", Results: prefix + "_results"}
	db := scenariotest.Open(t, backend, names.Jobs, names.Events, names.Results, prefix+"_groups", prefix+"_children")
	base := gormqueue.Store{DB: db, Tables: names, Wakeup: &queue.Wakeup{}}
	join, err := storagejoin.NewSQL(base, prefix)
	Must(t, err)
	Must(t, join.EnsureTables(ctx))
	return Fixture{base, join.ChildStore(), join}
}
func Start(t *testing.T, ctx context.Context, workers ...*worker.Worker) func() {
	t.Helper()
	run, stop := context.WithCancel(ctx)
	done := make([]chan struct{}, len(workers))
	for i, w := range workers {
		done[i] = make(chan struct{})
		go func(w *worker.Worker, d chan struct{}) { defer close(d); w.Run(run) }(w, done[i])
	}
	return func() {
		stop()
		for _, d := range done {
			<-d
		}
	}
}
func Config(t *testing.T, n int) worker.Config {
	return worker.Config{Concurrency: n, Poll: 5 * time.Millisecond, OnError: func(e error) { t.Error(e) }}
}
func Submit[S, R any](t *testing.T, ctx context.Context, store Store, p *workflow.Plan[S, R], id string, state S) {
	t.Helper()
	Must(t, store.Transact(ctx, func(tx queue.Transaction) error { return p.Enqueue(ctx, store, tx, id, "example", state, time.Now()) }))
}
func Await[S, R any](t *testing.T, ctx context.Context, store Store, p *workflow.Plan[S, R], id string) R {
	t.Helper()
	r, err := p.AwaitResult(ctx, store, id, 5*time.Millisecond)
	Must(t, err)
	return r
}
func RunSearch[S, C, R any](t *testing.T, ctx context.Context, f Fixture, id string, p *workflow.Plan[search.State[S, C], search.State[S, C]], child *workflow.Plan[C, R], state S) search.State[S, C] {
	t.Helper()
	Submit(t, ctx, f.Base, p, id, search.State[S, C]{Data: state})
	pw, err := p.NewWorker(f.Base, f.Base, Config(t, 2))
	Must(t, err)
	cw, err := child.NewWorker(f.Child, f.Base, Config(t, 8))
	Must(t, err)
	stop := Start(t, ctx, pw, cw)
	defer stop()
	return Await(t, ctx, f.Base, p, id)
}
