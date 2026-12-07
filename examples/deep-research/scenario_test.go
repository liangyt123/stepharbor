package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/examples/internal/exampletest"
)

func TestDeepResearchScenario(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			f := exampletest.Open(t, ctx, backend, "deep_research")
			root, node, err := plans(f.Join)
			exampletest.Must(t, err)
			exampletest.Submit(t, ctx, f.Base, root, "root", question{Path: "q", Depth: 2})
			// Commit the first spawn, then rebuild the root and recursive child plan.
			jobs, err := f.Base.Claim(ctx, "research-root.*", "1", 1, time.Minute)
			exampletest.Must(t, err)
			if len(jobs) != 1 {
				t.Fatal(jobs)
			}
			h, err := root.Handler(f.Base)
			exampletest.Must(t, err)
			tr, err := h(ctx, jobs[0])
			exampletest.Must(t, err)
			exampletest.Must(t, f.Base.Apply(ctx, jobs[0], tr))
			root, node, err = plans(f.Join)
			exampletest.Must(t, err)
			rw, err := root.NewWorker(f.Base, f.Base, exampletest.Config(t, 1))
			exampletest.Must(t, err)
			// Only one recursive worker: parents must suspend rather than occupy it
			// waiting for their own children. This would deadlock in a blocking tree.
			nw, err := node.NewWorker(f.Child, f.Base, exampletest.Config(t, 1))
			exampletest.Must(t, err)
			start := time.Now()
			stop := exampletest.Start(t, ctx, rw, nw)
			defer stop()
			got := exampletest.Await(t, ctx, f.Base, root, "root")
			if strings.Join(got.Leaves, ",") != "qaa,qab,qba,qbb" {
				t.Fatal(got)
			}
			t.Logf("SCENARIO_REPORT scenario=deep-research backend=%s depth=2 leaves=%d elapsed=%s", backend, len(got.Leaves), time.Since(start))
		})
	}
}
