package search

import (
	"reflect"
	"testing"

	"stepharbor/src/codec"
)

func TestIterationCheckpointCompatibility(t *testing.T) {
	type oldOutput struct {
		Parents    []string
		Branches   []int
		Comparison *string
		State      *int
	}
	type oldInput struct {
		Kind   string
		Round  int
		Index  int
		Seed   []string
		Result oldOutput
	}
	state, receipt := 7, "checked"
	old := oldInput{Kind: "join", Round: 2, Index: 1, Seed: []string{"seed"}, Result: oldOutput{Parents: []string{"a"}, Branches: []int{3}, Comparison: &receipt, State: &state}}
	for _, encoding := range []codec.Encoding{codec.JSON, codec.MessagePack} {
		options := codec.RecordOptions{Encoding: encoding}
		raw, err := options.Marshal(old)
		if err != nil {
			t.Fatal(err)
		}
		var next IterationInput[int, int, string, []string]
		if err := codec.UnmarshalRecord(raw, &next); err != nil {
			t.Fatal(err)
		}
		if next.Kind != old.Kind || next.Round != old.Round || next.Index != old.Index || !reflect.DeepEqual(next.Seed, old.Seed) || !reflect.DeepEqual(next.Result.Parents, old.Result.Parents) || !reflect.DeepEqual(next.Result.Branches, old.Result.Branches) || next.Result.Comparison == nil || *next.Result.Comparison != receipt || next.Result.State == nil || *next.Result.State != state {
			t.Fatalf("checkpoint mismatch: %+v", next)
		}
	}
}
