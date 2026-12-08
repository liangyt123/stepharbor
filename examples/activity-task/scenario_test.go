package main

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/worker"
	"github.com/liangyt123/stepharbor/src/workflow"
)

func TestActivitySQLScenario(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			persistence := scenariotest.TrackPersistence(t, "activity-task", backend)
			db := scenariotest.Open(t, backend, &award{}, "activity_test_jobs", "activity_test_events", "activity_test_results")
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			store := gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: "activity_test_jobs", Events: "activity_test_events", Results: "activity_test_results"}}
			if err := db.AutoMigrate(&award{}); err != nil {
				t.Fatal(err)
			}
			if err := store.EnsureTables(ctx); err != nil {
				t.Fatal(err)
			}
			plan, err := buildPlan()
			if err != nil {
				t.Fatal(err)
			}
			n := scenariotest.Size(30, 600)
			start := time.Now()
			for i := 0; i < n; i += 30 {
				err = store.Transact(ctx, func(tx queue.Transaction) error {
					items := make([]workflow.Submission[task], 0, 30)
					for j := i; j < min(i+30, n); j++ {
						participant := fmt.Sprintf("person%d", j/3)
						progress := 3
						if (j/3)%2 == 1 {
							progress = 1
						}
						items = append(items, workflow.Submission[task]{ID: fmt.Sprint(j), Subject: participant, State: task{Activity: "launch", Participant: participant, CompletedActions: progress}, ReadyAt: time.Now()})
					}
					return plan.EnqueueBatch(ctx, store, tx, items)
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			w, err := plan.NewWorker(store, nil, scenariotest.PersistenceVariant(t, worker.Config{Concurrency: 8, ObservePersistence: persistence, Poll: 5 * time.Millisecond, OnError: func(err error) { t.Error(err) }}))
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			go func() { defer close(done); w.Run(ctx) }()
			defer func() { cancel(); <-done }()
			for {
				var completed int64
				if err := db.Table(store.Tables.Results).Count(&completed).Error; err != nil {
					t.Fatal(err)
				}
				if completed == int64(n) {
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-time.After(10 * time.Millisecond):
				}
			}
			var rows []award
			if err := db.Find(&rows).Error; err != nil {
				t.Fatal(err)
			}
			if len(rows) != n/6 {
				t.Fatalf("expected %d unique awards, got %d", n/6, len(rows))
			}
			for _, row := range rows {
				if row.Points != 100 {
					t.Fatal(row)
				}
			}
			for i := 0; i < n; i++ {
				result, err := plan.AwaitResult(ctx, store, fmt.Sprint(i), 10*time.Millisecond)
				want := "goal met"
				if (i/3)%2 == 1 {
					want = "goal not met"
				}
				if err != nil || result != want {
					t.Fatalf("result %s want %s err=%v", result, want, err)
				}
			}
			elapsed := time.Since(start)
			t.Logf("SCENARIO_REPORT scenario=activity-task backend=%s jobs=%d elapsed=%s jobs_per_second=%.2f", backend, n, elapsed, float64(n)/elapsed.Seconds())
		})
	}
}
