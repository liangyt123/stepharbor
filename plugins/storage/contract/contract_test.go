package queue_test

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/libtnb/sqlite"
	"github.com/redis/go-redis/v9"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	memoryqueue "github.com/liangyt123/stepharbor/plugins/storage/memory"
	redisqueue "github.com/liangyt123/stepharbor/plugins/storage/redis"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/recovery"
	"github.com/liangyt123/stepharbor/src/worker"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type contractStore interface {
	queue.Store
	queue.Events
	queue.ResultReader
}

func TestDurableStoreContract(t *testing.T) {
	for _, backend := range []string{"memory", "sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			store := openContractStore(t, backend)
			t.Run("concurrent claims and completion", func(t *testing.T) {
				testClaimConcurrency(t, store)
			})
			t.Run("release unstarted lease", func(t *testing.T) {
				testReleaseUnstarted(t, store)
			})
			t.Run("literal prefix and non-UTC scheduling", func(t *testing.T) {
				testPrefixAndTime(t, store)
			})
			t.Run("transition state and fence invariants", func(t *testing.T) {
				testTransitionInvariants(t, store)
			})
			t.Run("worker retry callback and timeout", func(t *testing.T) {
				testWorkflow(t, store)
			})
			if sqlStore, ok := store.(gormqueue.Store); ok {
				t.Run("application effect rollback and outbox fencing", func(t *testing.T) {
					testSQLTransactions(t, sqlStore)
				})
			}
		})
	}
}

func TestSQLStoreUsesIndependentIndexesPerTable(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			first := openContractStore(t, backend).(gormqueue.Store)
			tables := queue.TableNames{Jobs: first.Tables.Jobs + "_other", Events: first.Tables.Events + "_other",
				Results: first.Tables.Results + "_other", Outbox: first.Tables.Outbox + "_other"}
			second, err := first.WithTables(tables)
			requireOK(t, err)
			t.Cleanup(func() {
				if err := first.DB.Migrator().DropTable(tables.Outbox, tables.Results, tables.Events, tables.Jobs); err != nil {
					t.Error(err)
				}
			})
			for range 2 {
				requireOK(t, second.(queue.TableInitializer).EnsureTables(context.Background()))
			}
			insert := func(table string) error {
				return first.DB.Table(table).Create(map[string]any{
					"job_id": "same", "event_key": "same", "payload": []byte("{}"), "received_at": time.Now().UTC(),
				}).Error
			}
			requireOK(t, insert(first.Tables.Events))
			requireOK(t, insert(tables.Events))
			if err := insert(tables.Events); err == nil {
				t.Fatal("second store accepted a duplicate event key")
			}
		})
	}
}

func openContractStore(t *testing.T, backend string) contractStore {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	id := "contract_" + strings.ToLower(rand.Text()[:12])
	if backend == "memory" {
		s, err := memoryqueue.New()
		requireOK(t, err)
		return s
	}
	if backend == "redis" {
		addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
		if addr == "" {
			t.Skip("set STEPHARBOR_REDIS_TEST_ADDR to a standalone test Redis")
		}
		client := redis.NewClient(&redis.Options{Addr: addr})
		t.Cleanup(func() { _ = client.Close() })
		requireOK(t, client.Ping(ctx).Err())
		root := "stepharbor:store:" + base64.RawURLEncoding.EncodeToString([]byte(id))
		t.Cleanup(func() {
			cleanup, done := context.WithTimeout(context.Background(), 5*time.Second)
			defer done()
			iter := client.Scan(cleanup, 0, root+":*", 0).Iterator()
			var keys []string
			for iter.Next(cleanup) {
				keys = append(keys, iter.Val())
			}
			if err := iter.Err(); err != nil {
				t.Error(err)
			}
			if len(keys) > 0 {
				if err := client.Del(cleanup, keys...).Err(); err != nil {
					t.Error(err)
				}
			}
		})
		return redisqueue.Store{Client: client, Prefix: id}
	}

	var dialector gorm.Dialector
	switch backend {
	case "sqlite":
		dialector = sqlite.Open(filepath.Join(t.TempDir(), "store.db"))
	case "postgres":
		dsn := os.Getenv("STEPHARBOR_POSTGRES_TEST_DSN")
		if dsn == "" {
			t.Skip("set STEPHARBOR_POSTGRES_TEST_DSN to a test database")
		}
		dialector = postgres.Open(dsn)
	case "mysql":
		dsn := os.Getenv("STEPHARBOR_MYSQL_TEST_DSN")
		if dsn == "" {
			t.Skip("set STEPHARBOR_MYSQL_TEST_DSN to a test database")
		}
		dialector = mysql.Open(dsn)
	}
	db, err := gorm.Open(dialector, &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if backend == "sqlite" && err != nil && strings.Contains(err.Error(), "requires cgo") {
		t.Skip("SQLite integration requires CGO")
	}
	requireOK(t, err)
	sqlDB, err := db.DB()
	requireOK(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if backend == "sqlite" {
		// The standalone SQLite examples serialize access to their database.
		sqlDB.SetMaxOpenConns(1)
	}
	tables := queue.TableNames{Jobs: id + "_jobs", Events: id + "_events", Results: id + "_results", Outbox: id + "_outbox"}
	t.Cleanup(func() {
		if err := db.Migrator().DropTable(tables.Outbox, tables.Results, tables.Events, tables.Jobs); err != nil {
			t.Error(err)
		}
	})
	store := gormqueue.Store{DB: db, Tables: tables, EnableOutbox: true}
	requireOK(t, store.EnsureTables(ctx))
	return store
}

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func eventually(t *testing.T, ctx context.Context, check func() bool) {
	t.Helper()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		if check() {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-tick.C:
		}
	}
}

func testClaimConcurrency(t *testing.T, store contractStore) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	const total = 48
	requireOK(t, store.Transact(ctx, func(tx queue.Transaction) error {
		for i := range total {
			job := queue.Job{ID: fmt.Sprintf("job-%02d", i), Kind: "concurrent.work", Version: "1",
				Subject: "test", Payload: []byte("original"), ReadyAt: time.Now().UTC()}
			if err := store.Enqueue(ctx, tx, job); err != nil {
				return err
			}
		}
		return nil
	}))

	var workers sync.WaitGroup
	start := make(chan struct{})
	completed := make(chan string, total)
	failures := make(chan error, 6)
	for range 6 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			for {
				jobs, err := store.Claim(ctx, "concurrent.*", "1", 2, 10*time.Second)
				if err != nil {
					failures <- err
					return
				}
				if len(jobs) == 0 {
					return
				}
				for _, job := range jobs {
					if job.Attempt != 1 || string(job.Payload) != "original" {
						failures <- fmt.Errorf("unexpected claim for %s: %+v", job.ID, job)
						return
					}
					change := queue.Transition{Complete: true, Result: []byte(`"done"`)}
					if err := store.Apply(ctx, job, change); err != nil {
						failures <- err
						return
					}
					select {
					case completed <- job.ID:
					case <-ctx.Done():
						return
					}
				}
			}
		}()
	}
	close(start)
	go func() {
		workers.Wait()
		close(completed)
		close(failures)
	}()
	seen := map[string]bool{}
	for id := range completed {
		if seen[id] {
			t.Errorf("%s completed twice", id)
		}
		seen[id] = true
		var result string
		requireOK(t, store.LoadResult(ctx, id, &result, recordcodec.UnmarshalRecord))
		if result != "done" {
			t.Errorf("%s result = %q", id, result)
		}
	}
	for err := range failures {
		t.Error(err)
	}
	if len(seen) != total {
		t.Errorf("completed %d of %d jobs", len(seen), total)
	}
}

func testPrefixAndTime(t *testing.T, store contractStore) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	requireOK(t, store.Transact(ctx, func(tx queue.Transaction) error {
		for i, kind := range []string{"distinctx.run", "distinct_.run"} {
			if err := store.Enqueue(ctx, tx, queue.Job{
				ID: fmt.Sprintf("prefix-%d", i), Kind: kind, Version: "1", Subject: "test",
				Payload: []byte("{}"), ReadyAt: time.Now().UTC(),
			}); err != nil {
				return err
			}
		}
		return store.Enqueue(ctx, tx, queue.Job{
			ID: "non-utc", Kind: "localtime.run", Version: "1", Subject: "test",
			Payload: []byte("{}"), ReadyAt: time.Now().In(time.FixedZone("UTC+8", 8*60*60)),
		})
	}))
	jobs, err := store.Claim(ctx, "distinct_.*", "1", 2, time.Second)
	requireOK(t, err)
	if len(jobs) != 1 || jobs[0].Kind != "distinct_.run" {
		t.Errorf("literal prefix matched other jobs: %+v", jobs)
	}
	jobs, err = store.Claim(ctx, "localtime.run", "1", 1, time.Second)
	requireOK(t, err)
	if len(jobs) != 1 {
		t.Errorf("now in UTC+8 should be immediately claimable, claimed %d jobs", len(jobs))
	}
}

func testWorkflow(t *testing.T, store contractStore) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	type state struct{ Status string }
	plan, err := workflow.Build(workflow.Spec[state, string]{Codec: recordcodec.RecordOptions{}, Name: "review", Version: "1", Start: "validate",
		Steps: map[string]workflow.Step[state]{
			"validate": {Next: []string{"review"}, Run: func(_ context.Context, step workflow.StepContext, s state) (workflow.Outcome[state], error) {
				if step.Attempt == 1 {
					return workflow.Outcome[state]{}, errors.New("transient failure")
				}
				s.Status = "validated"
				return workflow.Continue(s), nil
			}},
			"review": {Async: &workflow.Async[state]{
				Start: func(context.Context, workflow.StepContext, state, string) error { return nil },
				OnEvent: func(_ context.Context, _ workflow.StepContext, s state, payload []byte) (workflow.Outcome[state], error) {
					s.Status += ":" + string(payload)
					return workflow.Complete(s), nil
				},
				OnTimeout: func(_ context.Context, _ workflow.StepContext, s state) (workflow.Outcome[state], error) {
					s.Status += ":timeout"
					return workflow.Complete(s), nil
				},
				Timeout: 150 * time.Millisecond,
			}},
		},
		Result: func(s state) string { return s.Status },
	})
	requireOK(t, err)
	requireOK(t, store.Transact(ctx, func(tx queue.Transaction) error {
		for _, id := range []string{"with-event", "without-event"} {
			if err := plan.Enqueue(ctx, store, tx, id, "test", state{}, time.Now().UTC()); err != nil {
				return err
			}
		}
		return store.EmitEvent(ctx, tx, "with-event", workflow.CallbackKey("with-event", "review", 1, 0), []byte("accepted"))
	}))
	cfg := worker.Config{
		Concurrency: 3, Poll: 10 * time.Millisecond,
		Recovery: recovery.Policy{MaxAttempts: 3, BaseDelay: 15 * time.Millisecond, MaxDelay: 15 * time.Millisecond},
		OnError:  func(err error) { t.Error(err) }, Scheduling: worker.SchedulingPolicy{ClaimBatch: 3},
	}
	var notifierClient *redis.Client
	var stream string
	if sqlStore, ok := store.(gormqueue.Store); ok {
		if addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR"); addr != "" {
			notifierClient = redis.NewClient(&redis.Options{Addr: addr})
			stream = sqlStore.Tables.Jobs + ":ready:1"
			defer func() {
				_ = notifierClient.Del(context.Background(), stream).Err()
				_ = notifierClient.Close()
			}()
			cfg.Notifier = redisqueue.Notifier{Client: notifierClient, Prefix: sqlStore.Tables.Jobs, ConsumerID: "test"}
			cfg.Outbox = &queue.OutboxConfig{Poll: 10 * time.Millisecond, OnError: cfg.OnError}
		} else {
			sqlStore.EnableOutbox = false
			store = sqlStore
		}
	}
	w, err := plan.NewWorker(store, store, cfg)
	requireOK(t, err)
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.Run(ctx)
	}()
	defer func() { cancel(); <-done }()

	for id, want := range map[string]string{"with-event": "validated:accepted", "without-event": "validated:timeout"} {
		eventually(t, ctx, func() bool {
			result, err := plan.LoadResult(ctx, store, id)
			if errors.Is(err, queue.ErrResultPending) {
				return false
			}
			requireOK(t, err)
			if result != want {
				t.Fatalf("result for %s = %q, want %q", id, result, want)
			}
			return true
		})
	}
	if notifierClient != nil {
		eventually(t, ctx, func() bool {
			count, err := notifierClient.XLen(ctx, stream).Result()
			requireOK(t, err)
			return count > 0
		})
	}
}

func testSQLTransactions(t *testing.T, store gormqueue.Store) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	type award struct {
		ID string `gorm:"primaryKey;size:128"`
	}
	table := store.Tables.Jobs + "_award"
	t.Cleanup(func() {
		if err := store.DB.Migrator().DropTable(table); err != nil {
			t.Error(err)
		}
	})
	requireOK(t, store.DB.Table(table).AutoMigrate(&award{}))
	const id = "rollback-effect"
	requireOK(t, store.Transact(ctx, func(tx queue.Transaction) error {
		return store.Enqueue(ctx, tx, queue.Job{ID: id, Kind: "effect.run", Version: "1", Subject: "test",
			ReadyAt: time.Now().UTC(), Payload: []byte("{}")})
	}))
	jobs, err := store.Claim(ctx, "effect.*", "1", 1, time.Second)
	requireOK(t, err)
	if len(jobs) != 1 {
		t.Fatalf("claimed %d jobs, want one", len(jobs))
	}
	job := jobs[0]
	errRollback := errors.New("undo award")
	change := queue.Transition{Complete: true, Result: []byte(`"awarded"`), Effect: func(tx queue.Transaction) error {
		if err := tx.(*gorm.DB).Table(table).Create(&award{ID: id}).Error; err != nil {
			return err
		}
		return errRollback
	}}
	if err := store.Apply(ctx, job, change); !errors.Is(err, errRollback) {
		t.Fatalf("rollback error = %v", err)
	}
	var result string
	if err := store.LoadResult(ctx, id, &result, recordcodec.UnmarshalRecord); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("result survived rollback: %q, %v", result, err)
	}
	change.Effect = func(tx queue.Transaction) error { return tx.(*gorm.DB).Table(table).Create(&award{ID: id}).Error }
	requireOK(t, store.Apply(ctx, job, change))
	requireOK(t, store.LoadResult(ctx, id, &result, recordcodec.UnmarshalRecord))
	if result != "awarded" {
		t.Fatalf("unexpected committed effect result: %q", result)
	}
	messages, err := store.ClaimOutbox(ctx, 100, 3*time.Second)
	requireOK(t, err)
	for _, message := range messages {
		if message.JobID != id {
			continue
		}
		stale := message
		stale.Fence++
		if err := store.AckOutbox(ctx, stale); !errors.Is(err, queue.ErrLeaseLost) {
			t.Fatalf("stale outbox ack: %v", err)
		}
		requireOK(t, store.AckOutbox(ctx, message))
		return
	}
	t.Fatal("committed job is absent from the outbox")
}

func testReleaseUnstarted(t *testing.T, store contractStore) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	releaser, ok := store.(queue.LeaseReleaser)
	if !ok {
		t.Fatal("built-in store lacks release capability")
	}
	requireOK(t, store.Transact(ctx, func(tx queue.Transaction) error {
		return store.Enqueue(ctx, tx, queue.Job{ID: "release-test", Kind: "release.run", Version: "1", Subject: "test", Payload: []byte("checkpoint"), ReadyAt: time.Now().UTC()})
	}))
	jobs, err := store.Claim(ctx, "release.run", "1", 1, time.Minute)
	requireOK(t, err)
	if len(jobs) != 1 {
		t.Fatal(jobs)
	}
	first := jobs[0]
	requireOK(t, releaser.ReleaseUnstarted(ctx, first))
	if err := releaser.ReleaseUnstarted(ctx, first); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatal("stale release", err)
	}
	jobs, err = store.Claim(ctx, "release.run", "1", 1, time.Minute)
	requireOK(t, err)
	if len(jobs) != 1 {
		t.Fatal(jobs)
	}
	second := jobs[0]
	if second.Fence <= first.Fence || second.Attempt != first.Attempt || second.Generation != first.Generation || string(second.Payload) != "checkpoint" {
		t.Fatalf("release changed checkpoint or attempt: first=%+v second=%+v", first, second)
	}
	if err := releaser.ReleaseUnstarted(ctx, first); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatal("old fence released new owner", err)
	}
	if err := store.Apply(ctx, first, queue.Transition{Complete: true}); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatal("old fence committed", err)
	}
	requireOK(t, store.Apply(ctx, second, queue.Transition{Complete: true, Result: []byte("42")}))
}

func TestTerminalEffectComposition(t *testing.T) {
	var order []string
	sentinel := errors.New("abort")
	group := queue.NewEffectGroup(func(_ queue.Transaction, values []int) error {
		if len(values) != 1 || values[0] != 7 {
			t.Fatal(values)
		}
		order = append(order, "domain")
		return nil
	})(7)
	original := queue.Transition{Complete: true, Effect: group.Apply, BatchEffect: true, GroupedEffect: group}
	composed, err := original.WithTerminalEffect(func(queue.Transaction) error {
		order = append(order, "terminal")
		return sentinel
	})
	if err != nil || composed.BatchEffect || composed.GroupedEffect != nil || !original.BatchEffect {
		t.Fatalf("composition: %+v %v", composed, err)
	}
	if err := composed.Effect(nil); !errors.Is(err, sentinel) || strings.Join(order, ",") != "domain,terminal" {
		t.Fatalf("order=%v error=%v", order, err)
	}
	order = nil
	original.Effect = func(queue.Transaction) error { return sentinel }
	composed, err = original.WithTerminalEffect(func(queue.Transaction) error { t.Fatal("terminal after failed domain effect"); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if err = composed.Effect(nil); !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
	if _, err = (queue.Transition{Complete: true, BatchEffect: true}).WithTerminalEffect(group.Apply); err == nil {
		t.Fatal("invalid original accepted")
	}
	if _, err = (queue.Transition{Next: "next"}).WithTerminalEffect(group.Apply); err == nil {
		t.Fatal("nonterminal accepted")
	}
	if _, err = original.WithTerminalEffect(nil); err == nil {
		t.Fatal("nil terminal effect accepted")
	}
}

func BenchmarkClaimRetryBackends(b *testing.B) {
	for _, backend := range []string{"memory", "sqlite-memory", "sqlite-file"} {
		b.Run(backend, func(b *testing.B) {
			ctx := context.Background()
			var s contractStore
			if backend == "memory" {
				m, err := memoryqueue.New()
				if err != nil {
					b.Fatal(err)
				}
				s = m
			} else {
				dsn := filepath.Join(b.TempDir(), "bench.db") + "?_pragma=journal_mode(WAL)"
				if backend == "sqlite-memory" {
					dsn = "file:queue-benchmark?mode=memory&cache=shared&_pragma=journal_mode(MEMORY)"
				}
				db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
				if err != nil {
					b.Fatal(err)
				}
				conn, err := db.DB()
				if err != nil {
					b.Fatal(err)
				}
				conn.SetMaxOpenConns(1)
				b.Cleanup(func() { _ = conn.Close() })
				store := gormqueue.Store{DB: db}
				if err := store.EnsureTables(ctx); err != nil {
					b.Fatal(err)
				}
				s = store
			}
			if err := s.Transact(ctx, func(tx queue.Transaction) error {
				return s.Enqueue(ctx, tx, queue.Job{ID: "same", Kind: "work", Version: "1", Subject: "same", ReadyAt: time.Now(), Payload: []byte("state")})
			}); err != nil {
				b.Fatal(err)
			}
			cause := errors.New("retry")
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				jobs, err := s.Claim(ctx, "work", "1", 1, time.Second)
				if err != nil || len(jobs) != 1 {
					b.Fatal(jobs, err)
				}
				if err := s.Retry(ctx, jobs[0], time.Now(), cause); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
