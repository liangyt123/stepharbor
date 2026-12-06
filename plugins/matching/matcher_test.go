package matching

import (
	"context"
	"errors"
	"testing"
)

type scored struct {
	ID    int
	Score int
}

func TestMatcherTypedStages(t *testing.T) {
	var stages []string
	m := New(
		func(_ context.Context, target int) ([]int, error) {
			stages = append(stages, "recall")
			return []int{target, target + 1}, nil
		},
		func(target int, ids []int) []scored {
			stages = append(stages, "coarse")
			return []scored{{ID: ids[1], Score: target}}
		},
		func(_ context.Context, _ int, rows []scored) ([]scored, error) {
			stages = append(stages, "refine")
			rows[0].Score++
			return rows, nil
		},
	)
	got, err := m.Match(context.Background(), 10)
	if err != nil || len(got) != 1 || got[0] != (scored{ID: 11, Score: 11}) {
		t.Fatalf("match: %v %v", got, err)
	}
	if len(stages) != 3 || stages[0] != "recall" || stages[1] != "coarse" || stages[2] != "refine" {
		t.Fatal(stages)
	}
}

func TestMatcherStopsOnErrorAndEmpty(t *testing.T) {
	failure := errors.New("recall failed")
	for _, recallErr := range []error{failure, nil} {
		m := New(
			func(_ context.Context, _ string) ([]int, error) { return nil, recallErr },
			func(_ string, ids []int) []int {
				if recallErr != nil {
					t.Fatal("coarse after recall error")
				}
				return ids
			},
			func(_ context.Context, _ string, _ []int) ([]int, error) {
				t.Fatal("refine after empty coarse")
				return nil, nil
			},
		)
		got, err := m.Match(context.Background(), "query")
		if len(got) != 0 || !errors.Is(err, recallErr) {
			t.Fatalf("match: %v %v", got, err)
		}
	}
}

func TestMatcherCancellationAndOptionalRefine(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := New(
		func(_ context.Context, _ int) ([]int, error) {
			cancel()
			return []int{1}, nil
		},
		func(_ int, _ []int) []int {
			t.Fatal("coarse after cancellation")
			return nil
		},
		nil,
	)
	if _, err := m.Match(ctx, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	m = New(
		func(_ context.Context, x int) ([]int, error) { return []int{x}, nil },
		func(_ int, ids []int) []int { return ids },
		nil,
	)
	if got, err := m.Match(context.Background(), 42); err != nil || len(got) != 1 || got[0] != 42 {
		t.Fatalf("optional refine: %v %v", got, err)
	}
}
