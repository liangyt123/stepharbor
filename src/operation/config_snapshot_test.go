package operation

import (
	"context"
	"testing"

	"github.com/liangyt123/stepharbor/src/batch"
)

func TestBatchConfigSnapshot(t *testing.T) {
	cfg := batch.DefaultProcessorConfig()
	op, err := New(Config[int, int]{
		Name: "snapshot", Batch: &cfg,
		HandleMany: func(_ context.Context, values []int) []batch.Result[int] {
			results := make([]batch.Result[int], len(values))
			for i, value := range values {
				results[i].Value = value
			}
			return results
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxSize = -1
	if err := op.Start(context.Background()); err != nil {
		t.Fatalf("validated configuration was mutated: %v", err)
	}
	defer op.Close()
	if got, err := op.Execute(context.Background(), 42); err != nil || got != 42 {
		t.Fatalf("value=%d err=%v", got, err)
	}
}
