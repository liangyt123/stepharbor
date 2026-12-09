package sqlledger

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor/plugins/executor"
)

func TestRunnerRenewsAndRetriesNotification(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "runner.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	raw.SetMaxOpenConns(1)
	l, err := Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	spec := executor.Spec{ID: "run", Kind: "test", Deadline: time.Now().Add(time.Minute)}
	if _, err := l.Submit(ctx, spec); err != nil {
		t.Fatal(err)
	}
	var executed, notified atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- l.Run(ctx, RunnerConfig{
			Workers: 2, Lease: 600 * time.Millisecond, Poll: 10 * time.Millisecond, Repeatable: true,
			Execute: func(ctx context.Context, spec executor.Spec) (executor.Status, error) {
				if executed.Add(1) == 1 {
					close(started)
				}
				select {
				case <-release:
					return executor.Status{ID: spec.ID, State: executor.Succeeded}, nil
				case <-ctx.Done():
					return executor.Status{}, ctx.Err()
				}
			},
			Notify: func(context.Context, Record) error {
				if notified.Add(1) == 1 {
					return errors.New("lost callback acknowledgement")
				}
				return nil
			},
		})
	}()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(time.Second):
			t.Error("runner did not join")
		}
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	initial, err := l.Read(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Observe renewal rather than assuming a fixed scheduling delay.
	for {
		current, err := l.Read(ctx, spec.ID)
		if err != nil {
			t.Fatal(err)
		}
		if current.LeaseUntil.After(initial.LeaseUntil) {
			if current.Fence != initial.Fence {
				t.Fatal("running work reclaimed")
			}
			break
		}
		if !wait(ctx, 10*time.Millisecond) {
			t.Fatal(ctx.Err())
		}
	}
	close(release)
	for {
		current, err := l.Read(ctx, spec.ID)
		if err != nil {
			t.Fatal(err)
		}
		if current.Notified {
			if current.Status.State != executor.Succeeded || executed.Load() != 1 || notified.Load() != 2 {
				t.Fatal(current, executed.Load(), notified.Load())
			}
			break
		}
		if !wait(ctx, 10*time.Millisecond) {
			t.Fatal(ctx.Err())
		}
	}
}
