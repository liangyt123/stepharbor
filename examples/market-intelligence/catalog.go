package main

import "time"

func demoCatalog() (Catalog, Report) {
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
	return catalog, Report{Event: event, AsOf: asOf}
}
