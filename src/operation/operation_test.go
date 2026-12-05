package operation

import (
	"context"
	"errors"
	"testing"
	"time"

	"stepharbor/src/resource"
)

func TestExecuteReleasesMemoryAfterTimeout(t *testing.T) {
	budget, err := resource.NewBudget(2)
	if err != nil {
		t.Fatal(err)
	}
	var observations []Observation
	op, err := New(Config[int, int]{
		Name: "memory", Timeout: 30 * time.Millisecond, Memory: budget,
		MemorySize: func(int) int64 { return 2 },
		Observe:    func(observation Observation) { observations = append(observations, observation) },
		Handle: func(ctx context.Context, input int) (int, error) {
			if used, _ := budget.Stats(); used != 2 {
				t.Errorf("handler running with %d bytes reserved", used)
			}
			if input == 0 {
				<-ctx.Done()
				return 0, ctx.Err()
			}
			return input * 2, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := op.Execute(ctx, 0); !errors.Is(err, ErrNotStarted) {
		t.Fatalf("execute before start: %v", err)
	}
	if err := op.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer op.Close()
	if _, err := op.Execute(ctx, 0); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("execute timeout: %v", err)
	}
	if result, err := op.Execute(ctx, 7); err != nil || result != 14 {
		t.Fatalf("execute after timeout: %d, %v", result, err)
	}
	if used, _ := budget.Stats(); used != 0 {
		t.Fatalf("memory reservation leaked: %d", used)
	}
	if len(observations) != 2 || !errors.Is(observations[0].Err, context.DeadlineExceeded) || observations[1].Err != nil {
		t.Fatalf("unexpected observations: %+v", observations)
	}
	op.Close()
	if _, err := op.TryExecute(ctx, 7); !errors.Is(err, ErrClosed) {
		t.Fatalf("execute after close: %v", err)
	}
}
