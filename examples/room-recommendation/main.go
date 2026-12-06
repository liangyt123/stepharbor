// Room recommendation uses a cheap catalog score before loading live signals.
// Recall inexpensive catalog candidates, then rerank only the shortlist using live availability.
package main

import (
	"context"
	"fmt"
	"log"

	"stepharbor/plugins/matching"
	"stepharbor/plugins/rank"
	"stepharbor/plugins/retrieval"
)

type room struct {
	Name, Language, Topic string
	Popularity            float64
}

type query struct {
	Language, Topic string
}

type liveStatus struct {
	OpenSeats int
	LatencyMS int
}

func main() {
	// Use a small in-memory catalog; a real adapter could page through external data.
	source := retrieval.MemorySource[query, room]{
		Items: []room{
			{"Go Lounge", "en", "go", 1},
			{"Go Clinic", "en", "go", .8},
			{"Go Workshop", "en", "go", .6},
			{"Open Mic", "en", "music", .9},
			{"Go 中文交流", "zh", "go", 1},
		},
		Shard: func(_ query, r room) string { return r.Topic },
	}
	// Simulate costly live signals separately from catalog metadata.
	live := map[string]liveStatus{
		"Go Lounge":   {OpenSeats: 0, LatencyMS: 20},
		"Go Clinic":   {OpenSeats: 2, LatencyMS: 90},
		"Go Workshop": {OpenSeats: 4, LatencyMS: 20},
	}
	better := func(a, b retrieval.Scored[room]) bool {
		if a.Score == b.Score {
			return a.Value.Name < b.Value.Name
		}
		return a.Score > b.Score
	}
	// Define domain eligibility, cheap scoring and deterministic tie-breaking.
	strategy, err := retrieval.NewStrategy(source, retrieval.ScanConfig[query, room]{
		PageSize: 2,
		Eligible: func(_ context.Context, q query, r room) (bool, error) {
			return r.Language == q.Language && r.Topic == q.Topic, nil
		},
		Score: func(_ context.Context, _ query, r room) (float64, error) {
			return r.Popularity, nil
		},
		Better: better,
	})
	if err != nil {
		log.Fatal(err)
	}
	// Keep only the top three catalog candidates before checking live signals.
	retrieveCandidates := func(ctx context.Context, q query) ([]retrieval.Scored[room], error) {
		return strategy.TopK(ctx, q, 3)
	}
	// Reject full rooms and penalize latency; select the best two remaining candidates.
	rerankCandidates := func(_ context.Context, _ query, rooms []retrieval.Scored[room]) ([]retrieval.Scored[room], error) {
		return rank.Select(nil, rooms, 2, func(r retrieval.Scored[room]) (retrieval.Scored[room], bool) {
			status, ok := live[r.Value.Name]
			if !ok || status.OpenSeats == 0 {
				return r, false
			}
			r.Score = r.Score / (1 + float64(status.LatencyMS)/50)
			return r, true
		}, better), nil
	}

	// Compose retrieval and ranking; no durable task worker is needed here.
	matches, err := matching.NewRanker(retrieveCandidates, rerankCandidates).
		Match(context.Background(), query{Language: "en", Topic: "go"})
	if err != nil {
		log.Fatal(err)
	}
	for i, match := range matches {
		fmt.Printf("%d. %s (%.2f)\n", i+1, match.Value.Name, match.Score)
	}
}
