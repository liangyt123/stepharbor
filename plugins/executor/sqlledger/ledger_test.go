package sqlledger

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor/plugins/executor"
)

func TestLedgerRestartAndNotification(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "ledger.db")
	open := func() (*Ledger, func()) {
		t.Helper()
		db, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
		if err != nil {
			t.Fatal(err)
		}
		l, err := Open(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		return l, func() { _ = raw.Close() }
	}
	l, closeDB := open()
	spec := executor.Spec{ID: "run-1", Kind: "training", Deadline: time.Now().Add(time.Minute)}
	status, err := l.Submit(ctx, spec)
	if err != nil || status.State != executor.Queued {
		t.Fatal(status, err)
	}
	claims, err := l.Claim(ctx, 1, time.Minute)
	if err != nil || len(claims) != 1 {
		t.Fatal(claims, err)
	}
	claim := claims[0]
	status.State = executor.Succeeded
	if err := l.Finish(ctx, claim, status); err != nil {
		t.Fatal(err)
	}
	closeDB()
	l, closeDB = open()
	defer closeDB()
	got, err := l.Submit(ctx, spec)
	if err != nil || got.State != executor.Succeeded {
		t.Fatal(got, err)
	}
	changed := spec
	changed.Parameter = "other"
	if _, err := l.Submit(ctx, changed); !errors.Is(err, executor.ErrConflict) {
		t.Fatal(err)
	}
	pending, err := l.Pending(ctx, 2)
	if err != nil || len(pending) != 0 {
		t.Fatal(pending, err)
	}
	for range 2 {
		rows, err := l.Undelivered(ctx, 2)
		if err != nil || len(rows) != 1 || rows[0].Status.State != executor.Succeeded {
			t.Fatal(rows, err)
		}
	}
	if err := l.AckNotification(ctx, spec.ID); err != nil {
		t.Fatal(err)
	}
	if err := l.Finish(ctx, claim, status); err != nil {
		t.Fatal(err)
	}
	rows, err := l.Undelivered(ctx, 2)
	if err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	status.State = executor.Failed
	if err := l.Finish(ctx, claim, status); !errors.Is(err, executor.ErrConflict) {
		t.Fatal(err)
	}
}

func TestLeaseFencingAndExplicitRecovery(t *testing.T) {
	ctx := context.Background()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "lease.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	l, err := Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	spec := executor.Spec{ID: "run", Kind: "training", Deadline: time.Now().Add(time.Minute)}
	if _, err := l.Submit(ctx, spec); err != nil {
		t.Fatal(err)
	}
	first, err := l.Claim(ctx, 1, time.Minute)
	if err != nil || len(first) != 1 {
		t.Fatal(first, err)
	}
	other, err := l.ReclaimRepeatable(ctx, 1, time.Minute)
	if err != nil || len(other) != 0 {
		t.Fatal(other, err)
	}
	if err := l.Renew(ctx, first[0], time.Minute); err != nil {
		t.Fatal(err)
	}
	// Force expiry without a timing-dependent sleep.
	if err := db.Model(&row{}).Where("id = ?", spec.ID).Update("lease_until", time.Now().UTC().Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	other, err = l.Claim(ctx, 1, time.Minute)
	if err != nil || len(other) != 0 {
		t.Fatal("implicit replay", other, err)
	}
	second, err := l.ReclaimRepeatable(ctx, 1, time.Minute)
	if err != nil || len(second) != 1 || second[0].Fence <= first[0].Fence {
		t.Fatal(second, err)
	}
	status := executor.Status{ID: spec.ID, State: executor.Succeeded}
	if err := l.Renew(ctx, first[0], time.Minute); !errors.Is(err, ErrLeaseLost) {
		t.Fatal("stale renewal", err)
	}
	if err := l.Finish(ctx, first[0], status); !errors.Is(err, ErrLeaseLost) {
		t.Fatal("stale finish", err)
	}
	if err := l.Finish(ctx, second[0], status); err != nil {
		t.Fatal(err)
	}
	if err := l.Finish(ctx, first[0], status); !errors.Is(err, ErrLeaseLost) {
		t.Fatal("stale terminal acknowledgement", err)
	}
}
