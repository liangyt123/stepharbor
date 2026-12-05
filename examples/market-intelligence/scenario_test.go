package marketintelligence

import (
	"context"
	"testing"
	"time"

	"stepharbor/examples/internal/exampletest"
	"stepharbor/src/search"
)

func TestMarketIntelligenceScenario(t *testing.T) {
	asOf := time.Date(2025, 1, 15, 10, 0, 0, 0, time.UTC)
	event := Event{ID: "supply-cut", Topic: "memory", PublishedAt: asOf.Add(-time.Hour), AvailableAt: asOf.Add(-time.Minute)}
	companies := []Company{
		{Symbol: "DEMO_UP", Topic: "memory", Exposure: "producer", Relevance: 10, KnownAt: asOf.Add(-time.Hour)},
		{Symbol: "DEMO_DOWN", Topic: "memory", Exposure: "buyer", Relevance: 9, KnownAt: asOf.Add(-time.Hour)},
		{Symbol: "DEMO_MIX", Topic: "memory", Exposure: "equipment", Relevance: 8, KnownAt: asOf.Add(-time.Hour)},
		{Symbol: "FUTURE", Topic: "memory", Exposure: "unknown", Relevance: 100, KnownAt: asOf.Add(time.Hour)},
	}
	doc := func(id, symbol, family string, stage Stage, signal int) Document {
		return Document{ID: id, EventID: event.ID, Symbol: symbol, Family: family, Dimension: string(stage), PublishedAt: asOf.Add(-time.Hour), AvailableAt: asOf.Add(-time.Minute), Authority: 3, Signal: signal}
	}
	docs := []Document{
		doc("up-m", "DEMO_UP", "producer", Mechanism, 2),
		doc("up-copy", "DEMO_UP", "producer", Mechanism, 2),
		doc("up-c", "DEMO_UP", "inventory", Counter, 1),
		doc("up-p", "DEMO_UP", "expectations", Pricing, -2),
		doc("down-m", "DEMO_DOWN", "buyer", Mechanism, -2),
		doc("down-c", "DEMO_DOWN", "margin", Counter, -1),
		doc("down-p", "DEMO_DOWN", "expectations", Pricing, 1),
		doc("mix-m", "DEMO_MIX", "orders", Mechanism, 2),
		doc("mix-c", "DEMO_MIX", "demand", Counter, -2),
		doc("mix-p", "DEMO_MIX", "expectations", Pricing, 0),
	}
	future := doc("future-leak", "DEMO_UP", "future", Counter, -2)
	future.AvailableAt = asOf.Add(time.Hour)
	docs = append(docs, future)
	catalog := Catalog{Companies: companies, Documents: docs}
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
			r := exampletest.RunSearch(t, ctx, f, "market", p, child, Report{Event: event, AsOf: asOf})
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
