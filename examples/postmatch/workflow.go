// Package main wires the Postmatch v2 demo application.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/liangyt123/stepharbor/plugins/cache"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/plugins/matching"
	"github.com/liangyt123/stepharbor/plugins/retrieval"
	"github.com/liangyt123/stepharbor/src/operation"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/rank"
	"github.com/liangyt123/stepharbor/src/similarity"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type state struct {
	PostID     string                      `json:"post_id"`
	OwnerID    string                      `json:"owner_id"`
	Text       string                      `json:"text"`
	Media      []string                    `json:"media,omitempty"`
	Vector     []float32                   `json:"vector,omitempty"`
	Summary    string                      `json:"summary,omitempty"`
	Tags       []string                    `json:"tags,omitempty"`
	Candidates []retrieval.Scored[persona] `json:"candidates,omitempty"`
	Decisions  []decision                  `json:"decisions,omitempty"`
	Rejected   bool                        `json:"rejected,omitempty"`
}

type result map[string]any

type understanding struct {
	Summary string    `json:"summary"`
	Tags    []string  `json:"tags"`
	Vector  []float32 `json:"vector"`
}

type moderation struct {
	Allowed bool `json:"allowed"`
}

type reviewStart struct {
	JobID         string `json:"job_id"`
	EventKey      string `json:"event_key"`
	State         state  `json:"state"`
	CallbackURL   string `json:"callback_url"`
	CallbackToken string `json:"callback_token"`
}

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

type decision struct {
	PersonaID string `json:"persona_id"`
	Action    string `json:"action"`
	Comment   string `json:"comment,omitempty"`
}

type matchQuery struct {
	OwnerID string
	Topic   string
	Vector  similarity.UnitCosine
}

func buildWorkflow(source retrieval.ShardedSource[matchQuery, persona], memoryLoader cache.BatchLoader[int, string, [][]float32], startReview func(context.Context, workflow.StepContext, state, string) error, memoryVersion int, understandOp *operation.Operation[state, understanding], decideOp *operation.Operation[state, []decision]) (*workflow.Plan[state, result], error) {
	strategy, err := retrieval.NewStrategy[matchQuery, persona](source, retrieval.ScanConfig[matchQuery, persona]{
		PageSize: 100, Concurrency: 2,
		Eligible: func(_ context.Context, q matchQuery, p persona) (bool, error) {
			return p.Active && p.OwnerID != q.OwnerID, nil
		},
		Score: func(_ context.Context, q matchQuery, p persona) (float64, error) {
			return q.Vector.ScorePrepared(p.Vector, p.Norm), nil
		},
		Better: func(a, b retrieval.Scored[persona]) bool {
			if a.Score == b.Score {
				return a.Value.ID < b.Value.ID
			}
			return a.Score > b.Score
		},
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
				best = rank.InsertTopK(best, candidate, refinedLimit, func(a, b retrieval.Scored[persona]) bool {
					if a.Score == b.Score {
						return a.Value.ID < b.Value.ID
					}
					return a.Score > b.Score
				})
			}
		}
		return best, nil
	}
	matcher := matching.NewRanker(retrieveCandidates, rerankCandidates)
	return workflow.Build(workflow.Spec[state, result]{Codec: recordcodec.RecordOptions{}, Name: "postmatch", Version: "v1", Start: "normalize", Result: func(s state) result {
		status := "completed"
		if s.Rejected {
			status = "rejected"
		}
		return result{"post_id": s.PostID, "status": status, "summary": s.Summary, "matches": s.Decisions}
	}, Steps: map[string]workflow.Step[state]{
		"normalize": {Next: []string{"moderate"}, Run: func(_ context.Context, _ workflow.StepContext, s state) (workflow.Outcome[state], error) {
			s.Text = strings.TrimSpace(s.Text)
			if s.Text == "" && len(s.Media) == 0 {
				return workflow.Outcome[state]{}, errors.New("post requires text or media")
			}
			return workflow.GoTo(s, "moderate", workflow.EffectOption(statusEffect(s.PostID, "moderating"))), nil
		}},
		"moderate": {Next: []string{"understand", "finish"}, Async: &workflow.Async[state]{
			Start: startReview,
			OnEvent: func(_ context.Context, _ workflow.StepContext, s state, payload []byte) (workflow.Outcome[state], error) {
				var review moderation
				if err := json.Unmarshal(payload, &review); err != nil {
					return workflow.Outcome[state]{}, err
				}
				if !review.Allowed {
					s.Rejected = true
					return workflow.Complete(s, workflow.EffectOption(statusEffect(s.PostID, "rejected"))), nil
				}
				return workflow.GoTo(s, "understand", workflow.EffectOption(statusEffect(s.PostID, "understanding"))), nil
			},
			OnTimeout: func(_ context.Context, _ workflow.StepContext, s state) (workflow.Outcome[state], error) {
				s.Rejected = true
				return workflow.Complete(s, workflow.EffectOption(statusEffect(s.PostID, "rejected"))), nil
			},
			Timeout: 30 * time.Second,
		}},
		"understand": workflow.OperationStep([]string{"match"}, understandOp, func(s state) state { return s }, func(s state, u understanding) (workflow.Outcome[state], error) {
			s.Summary, s.Tags, s.Vector = u.Summary, u.Tags, u.Vector
			return workflow.GoTo(s, "match", workflow.EffectOption(statusEffect(s.PostID, "matching"))), nil
		}),
		"match": matching.WorkflowStep([]string{"decide"}, matcher, func(s state) matchQuery {
			topic := ""
			if len(s.Tags) > 0 {
				topic = s.Tags[0]
			}
			return matchQuery{OwnerID: s.OwnerID, Topic: topic, Vector: similarity.PrepareUnitCosine(s.Vector)}
		}, func(s state, ranked []retrieval.Scored[persona]) state {
			s.Candidates, s.Vector = ranked, nil
			return s
		}),
		"decide": workflow.OperationStep([]string{"act"}, decideOp, func(s state) state { return s }, func(s state, d []decision) (workflow.Outcome[state], error) {
			s.Decisions = d
			return workflow.GoTo(s, "act", workflow.EffectOption(statusEffect(s.PostID, "interacting"))), nil
		}),
		"act": {Next: []string{"finish"}, Run: func(_ context.Context, _ workflow.StepContext, s state) (workflow.Outcome[state], error) {
			out := workflow.GoTo(s, "finish")
			out.Effect = func(tx queue.Transaction) error {
				dbtx, ok := tx.(*gorm.DB)
				if !ok {
					return errors.New("interaction effect requires GORM transaction")
				}
				rows := make([]interaction, 0, len(s.Decisions))
				for _, d := range s.Decisions {
					rows = append(rows, interaction{PostID: s.PostID, PersonaID: d.PersonaID, Action: d.Action, Comment: d.Comment})
				}
				if len(rows) > 0 {
					if err := dbtx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "post_id"}, {Name: "persona_id"}}, DoNothing: true}).Create(&rows).Error; err != nil {
						return err
					}
				}
				return dbtx.Model(&post{}).Where("id = ?", s.PostID).Update("status", "interacting").Error
			}
			return out, nil
		}},
		"finish": {Run: func(_ context.Context, _ workflow.StepContext, s state) (workflow.Outcome[state], error) {
			return workflow.Complete(s, workflow.EffectOption(statusEffect(s.PostID, "completed"))), nil
		}},
	}})
}

func statusEffect(postID, status string) func(queue.Transaction) error {
	return func(tx queue.Transaction) error {
		db, ok := tx.(*gorm.DB)
		if !ok {
			return errors.New("status effect requires GORM transaction")
		}
		return db.Model(&post{}).Where("id = ?", postID).Update("status", status).Error
	}
}
