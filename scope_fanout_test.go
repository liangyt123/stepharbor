package stepharbor_test

import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/recovery"
	"github.com/liangyt123/stepharbor/src/workflow"
)

func TestScopedTask(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cfg := stepharbor.Config{Storage: appstorage.SQLite(filepath.Join(t.TempDir(), "task.db")), RecordCodec: recordcodec.RecordOptions{}}
	got, err := stepharbor.RunTask(ctx, cfg, "double", "1", "job", 21, double)
	must(t, err)
	if got != 42 {
		t.Fatal(got)
	}
	// Reopen the exact same identity; scoped cleanup must preserve results.
	must(t, stepharbor.WithApp(ctx, cfg, func(app *stepharbor.App) error {
		h, err := stepharbor.BindTask(app, "double", "1", double)
		if err != nil {
			return err
		}
		if err := app.Start(ctx); err != nil {
			return err
		}
		got, err := h.Await(ctx, "job")
		if err == nil && got != 42 {
			return errors.New("persisted result mismatch")
		}
		return err
	}))
	sentinel := errors.New("body failure")
	if err := stepharbor.WithApp(ctx, cfg, func(*stepharbor.App) error { return sentinel }); !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
}

func TestFanOut(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	type state struct {
		Items []int
		Total int
	}
	cfg := stepharbor.Config{Storage: appstorage.SQLite(filepath.Join(t.TempDir(), "fanout.db")), Workers: 2, RecordCodec: recordcodec.RecordOptions{}}
	must(t, stepharbor.WithApp(ctx, cfg, func(app *stepharbor.App) error {
		child, err := workflow.Flow(recordcodec.RecordOptions{}, "square", "1", func(n int) int { return n },
			workflow.Transform("square", func(_ context.Context, n int) (int, error) {
				if n < 0 {
					return 0, recovery.Permanent(errors.New("negative item"))
				}
				return n * n, nil
			}),
		)
		if err != nil {
			return err
		}
		h, err := stepharbor.FanOut(app, "fanout", "1", 3, 5*time.Second,
			func(_ context.Context, s state) ([]int, error) { return s.Items, nil },
			child,
			func(_ context.Context, s state, rows []int) (state, error) {
				for i, n := range rows {
					if n != s.Items[i]*s.Items[i] {
						return s, errors.New("result order mismatch")
					}
					s.Total += n
				}
				return s, nil
			},
		)
		if err != nil {
			return err
		}
		if err := app.Start(ctx); err != nil {
			return err
		}
		got, err := h.Run(ctx, "ok", state{Items: []int{3, 1, 2}})
		if err != nil {
			return err
		}
		if !got.Completed || got.Data.Total != 14 || got.Issued != 3 {
			t.Fatalf("fan-out result: %+v", got)
		}
		for id, bad := range map[string]state{"empty": {}, "over-budget": {Items: []int{1, 2, 3, 4}}, "child-failure": {Items: []int{-1}}} {
			if _, err := h.Run(ctx, id, bad); err == nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
				t.Fatalf("expected terminal job failure for %s, got %v", id, err)
			}
		}
		return nil
	}))
}
