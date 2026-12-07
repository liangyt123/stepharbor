package main

import (
	"context"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/examples/internal/exampletest"
	"github.com/liangyt123/stepharbor/src/search"
)

func TestMarketIntelligenceScenario(t *testing.T) {
	catalog, initial := demoCatalog()
	for _, backend := range []string{"sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			f := exampletest.Open(t, ctx, backend, "market_demo")
			child, err := catalog.Child()
			exampletest.Must(t, err)
			p, err := search.Build("market", "1", search.Limits{MaxRounds: 3, MaxPerRound: 3, MaxCandidates: 9, RoundTimeout: 20 * time.Second}, catalog.Strategy(), child, f.Join)
			exampletest.Must(t, err)
			start := time.Now()
			r := exampletest.RunSearch(t, ctx, f, "market", p, child, initial)
			if r.Status != search.Converged || r.Round != 3 || r.Issued != 9 || r.Data.Failed != 0 || len(r.Data.Assessments) != 3 {
				t.Fatal(r)
			}
			a := map[string]Assessment{}
			for _, v := range r.Data.Assessments {
				a[v.Company.Symbol] = v
				for _, id := range v.EvidenceIDs {
					if id == "future-leak" {
						t.Fatal("future evidence leaked")
					}
				}
			}
			if a["DEMO_UP"].Direction != "positive" || a["DEMO_UP"].MechanismCount != 1 || a["DEMO_UP"].PricingContext != "anticipated" {
				t.Fatal(a)
			}
			if a["DEMO_DOWN"].Direction != "negative" || a["DEMO_DOWN"].PricingContext != "potential_surprise" {
				t.Fatal(a)
			}
			if a["DEMO_MIX"].Direction != "uncertain" || !a["DEMO_MIX"].Conflicting {
				t.Fatal(a)
			}
			if _, ok := a["FUTURE"]; ok {
				t.Fatal("future exposure leaked")
			}
			t.Logf("SCENARIO_REPORT scenario=market-intelligence backend=%s rounds=%d evaluations=%d elapsed=%s", backend, r.Round, r.Issued, time.Since(start))
		})
	}
}
