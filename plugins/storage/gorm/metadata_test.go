package gorm

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/libtnb/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestLargeCheckpointMetadataOperations(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			db := scenariotest.Open(t, backend, "metadata_jobs", "metadata_events", "metadata_results", "metadata_outbox")
			for _, outbox := range []bool{false, true} {
				s := Store{DB: db, EnableOutbox: outbox, Tables: queue.TableNames{Jobs: "metadata_jobs", Events: "metadata_events", Results: "metadata_results", Outbox: "metadata_outbox"}}
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				if err := s.EnsureTables(ctx); err != nil {
					t.Fatal(err)
				}
				id := "ordinary"
				if outbox {
					id = "outbox"
				}
				payload := bytes.Repeat([]byte{0, 255, 128, 42}, 256<<10)
				if err := s.Transact(ctx, func(tx queue.Transaction) error {
					return s.Enqueue(ctx, tx, queue.Job{ID: id, Kind: "metadata.a", Version: "1", Subject: "test", ReadyAt: time.Now(), Payload: payload})
				}); err != nil {
					t.Fatal(err)
				}
				if outbox {
					msgs, err := s.ClaimOutbox(ctx, 10, time.Minute)
					if err != nil || len(msgs) != 1 || msgs[0].JobID != id || msgs[0].Fence != 1 {
						t.Fatalf("outbox=%v err=%v", msgs, err)
					}
					if err := s.AckOutbox(ctx, msgs[0]); err != nil {
						t.Fatal(err)
					}
				}
				jobs, err := s.Claim(ctx, "metadata.*", "1", 1, time.Minute)
				if err != nil || len(jobs) != 1 || !bytes.Equal(jobs[0].Payload, payload) {
					t.Fatalf("claim=%d err=%v", len(jobs), err)
				}
				job := jobs[0]
				deadline := time.Now().Add(time.Minute)
				if err := s.Apply(ctx, job, queue.Transition{Wait: &queue.Wait{Key: "event", Deadline: deadline}, KeepPayload: true, Payload: job.Payload}); err != nil {
					t.Fatal(err)
				}
				emit := func(value []byte) error {
					return s.Transact(ctx, func(tx queue.Transaction) error { return s.EmitEvent(ctx, tx, id, "event", value) })
				}
				if err := emit([]byte("yes")); err != nil {
					t.Fatal(err)
				}
				if err := emit([]byte("yes")); err != nil {
					t.Fatal(err)
				}
				if err := emit([]byte("no")); !errors.Is(err, ErrEventConflict) {
					t.Fatal(err)
				}
				got, err := s.Event(ctx, id, "event", deadline)
				if err != nil || string(got) != "yes" {
					t.Fatalf("event=%s err=%v", got, err)
				}
				jobs, err = s.Claim(ctx, "metadata.*", "1", 1, time.Minute)
				if err != nil || len(jobs) != 1 || !bytes.Equal(jobs[0].Payload, payload) {
					t.Fatalf("resumed claim=%d err=%v", len(jobs), err)
				}
				job = jobs[0]
				if err := s.Fail(ctx, job, errors.New("simulated")); err != nil {
					t.Fatal(err)
				}
				if err := s.ReplayFailed(ctx, "wrong.*", "1", id, time.Now()); !errors.Is(err, queue.ErrJobNotFailed) {
					t.Fatal(err)
				}
				if err := s.ReplayFailed(ctx, "metadata.*", "1", id, time.Now()); err != nil {
					t.Fatal(err)
				}
				if err := s.ReplayFailed(ctx, "metadata.*", "1", id, time.Now()); !errors.Is(err, queue.ErrJobNotFailed) {
					t.Fatal(err)
				}
				jobs, err = s.Claim(ctx, "metadata.*", "1", 1, time.Minute)
				if err != nil || len(jobs) != 1 || jobs[0].ReplayCount != 1 || jobs[0].Fence <= job.Fence || !bytes.Equal(jobs[0].Payload, payload) {
					t.Fatalf("replay claim=%d err=%v", len(jobs), err)
				}
				if err := s.Apply(ctx, jobs[0], queue.Transition{Complete: true}); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// Isolate the cost of decoding a job row versus reading only callback
// metadata; this is a query microbenchmark, not workflow throughput.
func BenchmarkLargeCheckpointProjection(b *testing.B) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(b.TempDir(), "projection.db")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		b.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = conn.Close() })
	s := Store{DB: db}
	ctx := context.Background()
	if err := s.EnsureTables(ctx); err != nil {
		b.Fatal(err)
	}
	payload := bytes.Repeat([]byte{0, 255, 128, 42}, 256<<10)
	if err := s.Transact(ctx, func(tx queue.Transaction) error {
		return s.Enqueue(ctx, tx, queue.Job{ID: "large", Kind: "bench", Version: "1", Subject: "test", ReadyAt: time.Now(), Payload: payload})
	}); err != nil {
		b.Fatal(err)
	}
	for _, project := range []bool{false, true} {
		name := "whole-row"
		if project {
			name = "metadata-only"
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				var row jobRow
				query := db.Table("workflow_jobs").Where("id = ?", "large")
				if project {
					query = query.Select("id", "state", "wait_key", "wait_until", "kind", "version")
				}
				if err := query.Take(&row).Error; err != nil {
					b.Fatal(err)
				}
				if row.ID != "large" || project && len(row.Payload) != 0 || !project && len(row.Payload) != len(payload) {
					b.Fatal("wrong projection")
				}
			}
		})
	}
}
