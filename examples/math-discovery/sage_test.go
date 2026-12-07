package main

import (
	"context"
	"github.com/liangyt123/stepharbor/plugins/sage"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSageEvidenceFlowsThroughExistingDAG(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	path := filepath.Join(t.TempDir(), "sage")
	script := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo 'SageMath version fixture'; exit 0; fi\ncat >/dev/null\necho '{\"Size\":7,\"Kernel\":1,\"Image\":7,\"Order\":3,\"Cycles\":[[1,1],[3,2]],\"Factors\":[]}'\n"
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	client, err := sage.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	c := Config{DB: filepath.Join(t.TempDir(), "sage.db"), ID: "sage", Rounds: 1, Workers: 3, Sage: client}
	ask := func(_ context.Context, prompt string) (explorationReply, error) {
		reply := explorationReply{Text: "unverified narrative"}
		if strings.Contains(prompt, "Task: Decompose") {
			if !strings.Contains(prompt, "polynomial-roots") || !strings.Contains(prompt, "matrix-det") {
				t.Error("catalog missing from planner")
			}

			reply.Math = &sage.Request{Operation: "cyclic-action", Args: []int{7, 4}}
		}
		if strings.Contains(prompt, "Task: Critically") && !strings.Contains(prompt, "Checked Sage evidence:") {
			t.Error("review missing receipt")
		}
		if strings.Contains(prompt, "unverified narrative") {
			t.Error("narrative leaked")
		}
		return reply, nil
	}
	report, err := explore(context.Background(), c, "inverse doubling in cyclic groups", ask)
	if err != nil {
		t.Fatal(err)
	}
	got := report.Values["r01-experiment"].MathEvidence
	if !report.SageEnabled || got == nil || string(got.Result["Order"]) != "3" || report.Values["r01-review"].MathEvidence == nil {
		t.Fatalf("%+v", report)
	}
	c.Resume = true
	_, err = explore(context.Background(), c, "inverse doubling in cyclic groups", func(context.Context, string) (explorationReply, error) {
		t.Error("resume executed model")
		return explorationReply{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
