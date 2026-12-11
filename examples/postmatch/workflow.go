package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/liangyt123/stepharbor/plugins/cache"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/plugins/retrieval"
	"github.com/liangyt123/stepharbor/src/operation"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/workflow"
)

func buildWorkflow(
	source retrieval.ShardedSource[matchQuery, persona],
	memoryLoader cache.BatchLoader[int, string, [][]float32],
	startReview func(context.Context, workflow.StepContext, state, string) error,
	memoryVersion int,
	understandOp *operation.Operation[state, understanding],
	decideOp *operation.Operation[state, []decision],
) (*workflow.Plan[state, result], error) {
	if understandOp == nil || decideOp == nil {
		return nil, errors.New("postmatch: understanding and decision operations are required")
	}
	matchPost, err := buildMatch(source, memoryLoader, memoryVersion)
	if err != nil {
		return nil, err
	}

	return workflow.Flow(recordcodec.RecordOptions{}, "postmatch", "v1", postResult,
		workflow.Do("normalize", normalizePost),
		workflow.Await("moderate", workflow.Async[state]{
			Start:   startReview,
			OnEvent: receiveReview,
			OnTimeout: func(_ context.Context, _ workflow.StepContext, s state) (workflow.Outcome[state], error) {
				return rejectPost(s), nil
			},
			Timeout: 30 * time.Second,
		}),
		workflow.Do("understand", understandPost(understandOp)),
		workflow.Transform("match", matchPost),
		workflow.Do("decide", decideInteractions(decideOp)),
		workflow.Do("act", writeInteractions),
		workflow.Do("finish", finishPost),
	)
}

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

type decision struct {
	PersonaID string `json:"persona_id"`
	Action    string `json:"action"`
	Comment   string `json:"comment,omitempty"`
}

func normalizePost(_ context.Context, s state) (workflow.Outcome[state], error) {
	s.Text = strings.TrimSpace(s.Text)
	if s.Text == "" && len(s.Media) == 0 {
		return workflow.Outcome[state]{}, errors.New("post requires text or media")
	}
	return workflow.Continue(s, workflow.EffectOption(statusEffect(s.PostID, "moderating"))), nil
}

func receiveReview(_ context.Context, _ workflow.StepContext, s state, payload []byte) (workflow.Outcome[state], error) {
	var review moderation
	if err := json.Unmarshal(payload, &review); err != nil {
		return workflow.Outcome[state]{}, err
	}
	if !review.Allowed {
		return rejectPost(s), nil
	}
	return workflow.Continue(s, workflow.EffectOption(statusEffect(s.PostID, "understanding"))), nil
}

func rejectPost(s state) workflow.Outcome[state] {
	s.Rejected = true
	return workflow.Complete(s, workflow.EffectOption(statusEffect(s.PostID, "rejected")))
}

func understandPost(op *operation.Operation[state, understanding]) func(context.Context, state) (workflow.Outcome[state], error) {
	return func(ctx context.Context, s state) (workflow.Outcome[state], error) {
		u, err := op.Execute(ctx, s)
		if err != nil {
			return workflow.Outcome[state]{}, err
		}
		s.Summary, s.Tags, s.Vector = u.Summary, u.Tags, u.Vector
		return workflow.Continue(s, workflow.EffectOption(statusEffect(s.PostID, "matching"))), nil
	}
}

func decideInteractions(op *operation.Operation[state, []decision]) func(context.Context, state) (workflow.Outcome[state], error) {
	return func(ctx context.Context, s state) (workflow.Outcome[state], error) {
		decisions, err := op.Execute(ctx, s)
		if err != nil {
			return workflow.Outcome[state]{}, err
		}
		s.Decisions = decisions
		return workflow.Continue(s, workflow.EffectOption(statusEffect(s.PostID, "interacting"))), nil
	}
}

func writeInteractions(_ context.Context, s state) (workflow.Outcome[state], error) {
	effect := func(tx queue.Transaction) error {
		db, ok := tx.(*gorm.DB)
		if !ok {
			return errors.New("interaction effect requires GORM transaction")
		}
		rows := make([]interaction, 0, len(s.Decisions))
		for _, d := range s.Decisions {
			rows = append(rows, interaction{PostID: s.PostID, PersonaID: d.PersonaID, Action: d.Action, Comment: d.Comment})
		}
		if len(rows) > 0 {
			if err := db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "post_id"}, {Name: "persona_id"}}, DoNothing: true}).Create(&rows).Error; err != nil {
				return err
			}
		}
		return db.Model(&post{}).Where("id = ?", s.PostID).Update("status", "interacting").Error
	}
	return workflow.Continue(s, workflow.EffectOption(effect)), nil
}

func finishPost(_ context.Context, s state) (workflow.Outcome[state], error) {
	return workflow.Complete(s, workflow.EffectOption(statusEffect(s.PostID, "completed"))), nil
}

func postResult(s state) result {
	status := "completed"
	if s.Rejected {
		status = "rejected"
	}
	return result{"post_id": s.PostID, "status": status, "summary": s.Summary, "matches": s.Decisions}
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
