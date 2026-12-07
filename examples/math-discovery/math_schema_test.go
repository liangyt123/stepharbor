package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"stepharbor/plugins/lean"
	"stepharbor/plugins/sage"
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
			if !strings.Contains(string(schemas["compute"]), `"matrix-det"`) || !strings.Contains(string(schemas["compute"]), `"maxItems":17`) {
				t.Fatalf("missing catalog constraints: %s", schemas["compute"])
			}
		})
	}
	if _, err := mathSchemas(mathTools{}); err == nil {
		t.Fatal("advertised graph without a configured backend")
	}
}
