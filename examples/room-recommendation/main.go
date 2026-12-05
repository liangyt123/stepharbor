// Room recommendation uses a cheap catalog score before loading live signals.
package main

import (
	"context"
	"fmt"
	"log"

	"stepharbor/src/matching"
	"stepharbor/src/rank"
	"stepharbor/src/retrieval"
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
	retrieveCandidates := func(ctx context.Context, q query) ([]retrieval.Scored[room], error) {
		return strategy.TopK(ctx, q, 3)
	}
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

	matches, err := matching.NewRanker(retrieveCandidates, rerankCandidates).
		Match(context.Background(), query{Language: "en", Topic: "go"})
	if err != nil {
		log.Fatal(err)
	}
	for i, match := range matches {
		fmt.Printf("%d. %s (%.2f)\n", i+1, match.Value.Name, match.Score)
	}
}
