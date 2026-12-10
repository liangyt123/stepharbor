package gorm

import (
	"context"
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestPostgresClaimAndResultCommit(t *testing.T) {
	const jobs, events, results = "PgClaim_jobs", "PgClaim_events", "PgClaim_results"
	db := scenariotest.Open(t, "postgres", jobs, events, results)
	s := Store{DB: db, Tables: queue.TableNames{Jobs: jobs, Events: events, Results: results}, Wakeup: &queue.Wakeup{}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.EnsureTables(ctx))
	must(s.Transact(ctx, func(tx queue.Transaction) error {
		now := time.Now()
		return s.EnqueueBatch(ctx, tx, []queue.Job{
			{ID: "first", Kind: "underscore_.task", Version: "1", Subject: "a", Payload: []byte("a"), ReadyAt: now.Add(-time.Second)},
			{ID: "other-route", Kind: "underscorea.task", Version: "1", Subject: "b", Payload: []byte("b"), ReadyAt: now},
			{ID: "second", Kind: "underscore_.task", Version: "1", Subject: "c", Payload: []byte("c"), ReadyAt: now},
		})
	}))
	var job queue.Job
	must(db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var first jobRow
		if err := tx.Table(jobs).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", "first").Take(&first).Error; err != nil {
			return err
		}
		claimed, err := s.Claim(ctx, "underscore_.*", "1", 3, time.Minute)
		if err != nil {
			return err
		}
		if len(claimed) != 1 || claimed[0].ID != "second" || claimed[0].Fence != 1 || string(claimed[0].Payload) != "c" {
			t.Fatalf("claim selected a locked row or a different route: %+v", claimed)
		}
		job = claimed[0]
		return nil
	}))
	transition := queue.Transition{Complete: true, Result: []byte{0, 1, 255}}
	stale := job
	stale.Fence++
	if err := s.Apply(ctx, stale, transition); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("incorrect stale fence outcome: %v", err)
	}
	row := resultRow{JobID: job.ID, Payload: []byte("duplicate")}
	must(db.Table(results).Create(&row).Error)
	ready := s.ReadySignal()
	result, release := s.SubscribeResult(job.ID)
	defer release()
	if err := s.Apply(ctx, job, transition); err == nil {
		t.Fatal("duplicate result should roll back completion")
	}
	select {
	case <-result:
		t.Fatal("rolled-back result notified waiter")
	default:
	}
	must(db.Table(results).Where("job_id = ?", job.ID).Delete(&resultRow{}).Error)
	must(s.Apply(ctx, job, transition))
	select {
	case <-result:
	default:
		t.Fatal("acknowledged result did not notify waiter")
	}
	select {
	case <-ready:
		t.Fatal("plain completion woke workers with no ready work")
	default:
	}
	must(db.Table(results).Where("job_id = ?", job.ID).Take(&row).Error)
	if string(row.Payload) != string(transition.Result) {
		t.Fatalf("result changed: %v", row.Payload)
	}
}
