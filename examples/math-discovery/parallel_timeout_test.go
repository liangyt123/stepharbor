package main

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/src/worker"
)

func TestMathServiceWorkerBudget(t *testing.T) {
	c := Config{DB: filepath.Join(t.TempDir(), "budget.db"), Workers: 1}
	cfg := c.graphConfig()
	for _, name := range []string{"math-prove", "math-refute", "math-formalize", "math-compute", "math-tool-node", "math-catalog"} {
		var w worker.Config
		if err := cfg.ConfigureWorker(stepharbor.WorkerInfo{Name: name}, &w); err != nil {
			t.Fatal(err)
		}
		want := 4 * time.Minute
		if name == "math-catalog" {
			want = 0
		}
		if w.Timeout != want {
			t.Fatalf("%s timeout = %s, want %s", name, w.Timeout, want)
		}
	}
	// Check the actual durable handler context without sleeping for minutes.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	app, err := stepharbor.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	h, err := stepharbor.BindTask(app, "math-prove", "budget-test", func(ctx context.Context, _ int) (bool, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) < 3*time.Minute || time.Until(deadline) > 4*time.Minute {
			return false, fmt.Errorf("unexpected worker deadline: %v", deadline)
		}
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := h.Submit(ctx, "budget", 1); err != nil {
		t.Fatal(err)
	}
	if ok, err := h.Await(ctx, "budget"); err != nil || !ok {
		t.Fatalf("durable proof worker budget: ok=%v err=%v", ok, err)
	}
}
