package main

import (
	"context"
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/liangyt123/stepharbor/plugins/lean"
	"github.com/liangyt123/stepharbor/plugins/sage"
)

func TestMathSchemaBackends(t *testing.T) {
	check := func(context.Context, Candidate) (Receipt, error) { return Receipt{}, nil }
	native := func(context.Context, lean.NativeInput) (lean.NativeResult, error) { return lean.NativeResult{}, nil }
	for _, tc := range []struct {
		name                   string
		tools                  mathTools
		operations             string
		proof, compute, native bool
	}{
		{"proof only", mathTools{check: check}, `["prove","refute"]`, true, false, false},
		{"native proof", mathTools{check: check, native: native}, `["prove","refute"]`, true, false, true},
		{"compute only", mathTools{sage: &sage.Client{}}, `["compute"]`, false, true, false},
		{"both", mathTools{check: check, native: native, sage: &sage.Client{}}, `["compute","prove","refute"]`, true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			schemas, err := mathSchemas(tc.tools)
			if err != nil {
				t.Fatal(err)
			}
			var job mathSchema
			if err := json.Unmarshal(schemas["research"], &job); err != nil {
				t.Fatal(err)
			}
			fields := mathSchemaFields(job)
			_, proof := fields["Proof"]
			_, compute := fields["Compute"]
			ops, err := json.Marshal(fields["Operation"].(map[string]any)["enum"])
			if err != nil || string(ops) != tc.operations || proof != tc.proof || compute != tc.compute || fields["result"] != nil || fields["Result"] != nil {
				t.Fatalf("wrong graph schema: %s", schemas["research"])
			}
			if strings.Contains(string(schemas["proof"]), `"Proposition":`) != tc.native || strings.Contains(string(schemas["formalize"]), `"Proposition":`) != tc.native {
				t.Fatalf("wrong native schema: %s %s", schemas["proof"], schemas["formalize"])
			}
			var catalog map[string]struct{ MaxArgs int }
			if err := json.Unmarshal([]byte(sage.Catalog()), &catalog); err != nil {
				t.Fatal(err)
			}
			var names []string
			maxArgs := 0
			for name, d := range catalog {
				names = append(names, name)
				maxArgs = max(maxArgs, d.MaxArgs)
			}
			sort.Strings(names)
			var schema struct {
				Properties struct {
					Operation struct{ Enum []string }
					Args      struct{ MaxItems int }
				}
			}
			if err := json.Unmarshal(schemas["compute"], &schema); err != nil || !reflect.DeepEqual(schema.Properties.Operation.Enum, names) || schema.Properties.Args.MaxItems != maxArgs {
				t.Fatalf("missing catalog constraints: %s (%v)", schemas["compute"], err)
			}
		})
	}
	if _, err := mathSchemas(mathTools{}); err == nil {
		t.Fatal("advertised graph without a configured backend")
	}
}
