package sqlledger

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"stepharbor/plugins/executor"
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
	status.State = executor.Succeeded
	if err := l.Finish(ctx, status); err != nil {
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
	if err := l.Finish(ctx, status); err != nil {
		t.Fatal(err)
	}
	rows, err := l.Undelivered(ctx, 2)
	if err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	status.State = executor.Failed
	if err := l.Finish(ctx, status); !errors.Is(err, executor.ErrConflict) {
		t.Fatal(err)
	}
}
