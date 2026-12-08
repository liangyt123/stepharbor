package operation

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/batch"
	"github.com/liangyt123/stepharbor/src/resource"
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

func TestAdmissionFailureObserved(t *testing.T) {
	for _, batched := range []bool{false, true} {
		t.Run(map[bool]string{false: "direct", true: "batch"}[batched], func(t *testing.T) {
			budget, err := resource.NewBudget(1)
			if err != nil {
				t.Fatal(err)
			}
			observed := make(chan Observation, 1)
			cfg := Config[int, int]{
				Name: "admission", Memory: budget,
				MemorySize: func(int) int64 { return 2 },
				Observe:    func(o Observation) { observed <- o },
				Handle:     func(context.Context, int) (int, error) { panic("unexpected handler") },
			}
			if batched {
				options := batch.DefaultProcessorConfig()
				cfg.Batch = &options
				cfg.HandleMany = func(context.Context, []int) []batch.Result[int] { panic("unexpected batch handler") }
			}
			op, err := New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if err := op.Start(ctx); err != nil {
				t.Fatal(err)
			}
			defer op.Close()
			if _, err := op.Execute(ctx, 1); !errors.Is(err, resource.ErrBudgetExceeded) {
				t.Fatalf("err=%v", err)
			}
			select {
			case o := <-observed:
				if !errors.Is(o.Err, resource.ErrBudgetExceeded) {
					t.Fatalf("observation=%+v", o)
				}
			case <-ctx.Done():
				t.Fatal("missing observation")
			}
			if used, _ := budget.Stats(); used != 0 {
				t.Fatalf("leaked budget: %d", used)
			}
		})
	}
}
