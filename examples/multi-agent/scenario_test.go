package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/examples/internal/exampletest"
	"github.com/liangyt123/stepharbor/src/search"
)

func TestMultiAgentScenario(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			f := exampletest.Open(t, ctx, backend, "multi_agent")
			strategy, child, err := reviewSetup()
			exampletest.Must(t, err)
			p, err := search.Build("collaboration", "1", reviewLimits(), strategy, child, f.Join)
			exampletest.Must(t, err)
			start := time.Now()
			r := exampletest.RunSearch(t, ctx, f, "review", p, child, discussion{Draft: "release plan"})
			if r.Status != search.Converged || r.Round != 2 || r.Issued != 4 || !r.Data.Approved || strings.Join(r.Data.Feedback, ",") != "tests,rollback" {
				t.Fatal(r)
			}
			t.Logf("SCENARIO_REPORT scenario=multi-agent backend=%s rounds=%d reviews=%d elapsed=%s", backend, r.Round, r.Issued, time.Since(start))
		})
	}
}
