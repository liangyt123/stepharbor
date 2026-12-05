package batch

import (
	"errors"
	"reflect"
	"testing"
)

func TestAlign(t *testing.T) {
	missing := errors.New("missing")
	invalid := errors.New("invalid value")
	queryErr := errors.New("query failed")
	keys := []string{"b", "a", "b", "missing", "invalid"}
	values := map[string]Result[[]int]{
		"a":       {Value: []int{1}},
		"b":       {Value: []int{2}},
		"invalid": {Err: invalid},
	}
	clone := func(v []int) []int { return append([]int(nil), v...) }
	results := Align(keys, values, nil, missing, clone)
	if len(results) != len(keys) || !reflect.DeepEqual(results[0].Value, []int{2}) ||
		!reflect.DeepEqual(results[1].Value, []int{1}) {
		t.Fatalf("unexpected order: %v", results)
	}
	results[0].Value[0] = 99
	if results[2].Value[0] != 2 || values["b"].Value[0] != 2 {
		t.Fatal("mutable value was shared")
	}
	if !errors.Is(results[3].Err, missing) || !errors.Is(results[4].Err, invalid) {
		t.Fatalf("unexpected row errors: %v", results)
	}
	if result := Align([]string{"missing"}, values, nil, nil, clone)[0]; result.Err != nil || result.Value != nil {
		t.Fatalf("missing collection must be empty: %v", result)
	}
	for _, result := range Align(keys, values, queryErr, missing, clone) {
		if !errors.Is(result.Err, queryErr) || result.Value != nil {
			t.Fatalf("query failure leaked a partial result: %v", result)
		}
	}
}
