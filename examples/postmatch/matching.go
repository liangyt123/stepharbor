package main

import (
	"context"
	"math"

	"github.com/liangyt123/stepharbor/plugins/cache"
	"github.com/liangyt123/stepharbor/plugins/matching"
	"github.com/liangyt123/stepharbor/plugins/retrieval"
	"github.com/liangyt123/stepharbor/src/rank"
	"github.com/liangyt123/stepharbor/src/similarity"
)

type persona struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	OwnerID   string    `json:"owner_id"`
	Interests []string  `json:"interests"`
	Active    bool      `json:"active"`
	Topic     string    `json:"-"`
	Vector    []float32 `json:"-"`
	Norm      float64   `json:"-"`
}

type matchQuery struct {
	OwnerID string
	Topic   string
	Vector  similarity.UnitCosine
}

func buildMatch(
	source retrieval.ShardedSource[matchQuery, persona],
	memoryLoader cache.BatchLoader[int, string, [][]float32],
	memoryVersion int,
) (func(context.Context, state) (state, error), error) {
	strategy, err := retrieval.NewStrategy[matchQuery, persona](source, retrieval.ScanConfig[matchQuery, persona]{
		PageSize: 100, Concurrency: 2,
		Eligible: func(_ context.Context, q matchQuery, p persona) (bool, error) {
			return p.Active && p.OwnerID != q.OwnerID, nil
		},
		Score: func(_ context.Context, q matchQuery, p persona) (float64, error) {
			return q.Vector.ScorePrepared(p.Vector, p.Norm), nil
		},
		Better: higherScore,
	})
	if err != nil {
		return nil, err
	}
	const coarseLimit, refinedLimit = 50, 3
	retrieveCandidates := func(ctx context.Context, q matchQuery) ([]retrieval.Scored[persona], error) {
		return strategy.TopK(ctx, q, coarseLimit)
	}
	rerankCandidates := func(ctx context.Context, q matchQuery, candidates []retrieval.Scored[persona]) ([]retrieval.Scored[persona], error) {
		ids := make([]string, len(candidates))
		for i, candidate := range candidates {
			ids[i] = candidate.Value.ID
		}
		memories, err := memoryLoader.GetMany(ctx, memoryVersion, ids)
		if err != nil {
			return nil, err
		}
		best := make([]retrieval.Scored[persona], 0, refinedLimit)
		for _, candidate := range candidates {
			labels := 0.0
			if candidate.Value.Topic != "" && candidate.Value.Topic == q.Topic {
				labels = 1
			}
			score := .60*candidate.Score + .25*labels + .15*similarity.MeanTopCosine(q.Vector, memories[candidate.Value.ID], 3)
			candidate.Score = math.Round(score*1e6) / 1e6
			if candidate.Score >= .5 {
				best = rank.InsertTopK(best, candidate, refinedLimit, higherScore)
			}
		}
		return best, nil
	}
	matcher := matching.NewRanker(retrieveCandidates, rerankCandidates)
	return func(ctx context.Context, s state) (state, error) {
		topic := ""
		if len(s.Tags) > 0 {
			topic = s.Tags[0]
		}
		ranked, err := matcher.Match(ctx, matchQuery{
			OwnerID: s.OwnerID,
			Topic:   topic,
			Vector:  similarity.PrepareUnitCosine(s.Vector),
		})
		if err != nil {
			return s, err
		}
		s.Candidates, s.Vector = ranked, nil
		return s, nil
	}, nil
}

func higherScore(a, b retrieval.Scored[persona]) bool {
	if a.Score == b.Score {
		return a.Value.ID < b.Value.ID
	}
	return a.Score > b.Score
}
