package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"stepharbor/src/search"
	"stepharbor/src/workflow"
)

const shardSize = 500
const maxMembers = 10000

type shard struct {
	Message message
	First   int
	Last    int
	Result  receipt
}

type receipt struct {
	First  int
	Last   int
	Online int
}

type fanout struct {
	Message message
	Members int
	Shards  int
	Online  int
	Done    bool
}

// The parent generates at most twenty range-based tasks for a 10,000-member
// fixture. The body is stored once; checkpoints contain only small metadata.
func setup(store *chatStore) (search.Strategy[fanout, shard, receipt], *workflow.Plan[shard, receipt], error) {
	child, err := workflow.Build(workflow.Spec[shard, receipt]{
		Name: "chat-shard", Version: "1", Start: "deliver",
		Result: func(s shard) receipt { return s.Result },
		Steps: map[string]workflow.Step[shard]{
			"deliver": {Run: func(ctx context.Context, _ workflow.StepContext, s shard) (workflow.Outcome[shard], error) {
				var users []member
				if err := store.db.WithContext(ctx).Where("`group` = ? AND user BETWEEN ? AND ?", s.Message.Group, s.First, s.Last).Order("user").Find(&users).Error; err != nil {
					return workflow.Outcome[shard]{}, err
				}
				if len(users) != s.Last-s.First+1 {
					return workflow.Outcome[shard]{}, errors.New("fixture membership changed")
				}
				rows := make([]delivery, 0, len(users))
				for _, u := range users {
					if u.Online && u.User != s.Message.From {
						rows = append(rows, delivery{MessageID: s.Message.ID, User: u.User, Group: s.Message.Group, Seq: s.Message.Seq})
					}
				}
				s.Result = receipt{First: s.First, Last: s.Last, Online: len(rows)}
				// The child result and all notification intents commit together.
				if len(rows) == 0 {
					return workflow.Complete(s), nil
				}
				// Commit the entire shard as one grouped effect.
				return workflow.CompleteWithGroupedEffect(s, commitDeliveries(rows)), nil
			}},
		},
	})
	if err != nil {
		return search.Strategy[fanout, shard, receipt]{}, nil, err
	}
	strategy := search.Strategy[fanout, shard, receipt]{
		Generate: func(ctx context.Context, s fanout, limit int) ([]shard, error) {
			if s.Members < 1 || s.Members > maxMembers {
				return nil, errors.New("invalid membership bound")
			}
			var stored message
			if err := store.db.WithContext(ctx).First(&stored, "id = ?", s.Message.ID).Error; err != nil {
				return nil, err
			}
			// A parent can only distribute a previously accepted message.
			if stored.Group != s.Message.Group || stored.Seq != s.Message.Seq || stored.From != s.Message.From {
				return nil, errors.New("message identity mismatch")
			}
			var count int64
			if err := store.db.WithContext(ctx).Model(&member{}).Where("`group` = ?", s.Message.Group).Count(&count).Error; err != nil {
				return nil, err
			}
			if count != int64(s.Members) {
				return nil, errors.New("fixture membership count mismatch")
			}
			n := (s.Members + shardSize - 1) / shardSize
			if n > limit {
				return nil, errors.New("shard budget exceeded")
			}
			out := make([]shard, 0, n)
			for first := 1; first <= s.Members; first += shardSize {
				last := min(first+shardSize-1, s.Members)
				out = append(out, shard{Message: s.Message, First: first, Last: last})
			}
			return out, nil
		},
		Update: func(_ context.Context, s fanout, rows []search.Evaluation[shard, receipt]) (fanout, error) {
			if len(rows) != (s.Members+shardSize-1)/shardSize {
				return s, errors.New("incomplete fan-out")
			}
			// Validate every joined child, including its expected range.
			for i, r := range rows {
				first := i*shardSize + 1
				last := min(first+shardSize-1, s.Members)
				if r.Failed || r.Cancelled || r.Candidate.First != first || r.Candidate.Last != last || r.Value.First != first || r.Value.Last != last || r.Value.Online < 0 || r.Value.Online > last-first+1 {
					return s, fmt.Errorf("invalid shard receipt %d", i)
				}
				s.Online += r.Value.Online
			}
			s.Shards = len(rows)
			s.Done = true
			return s, nil
		},
		Stop: func(s fanout) bool { return s.Done },
	}
	return strategy, child, nil
}

func limits() search.Limits {
	return search.Limits{MaxRounds: 1, MaxPerRound: 20, MaxCandidates: 20, RoundTimeout: 30 * time.Second}
}

// Only the message identity, sender and sequence travel through the workflow.
func metadata(m message) message {
	m.Body = ""
	return m
}

// Seed a static membership snapshot with even-numbered members online.
func seed(ctx context.Context, db *gorm.DB, group string, n int) error {
	if n < 1 || n > maxMembers {
		return errors.New("invalid membership size")
	}
	rows := make([]member, 0, n)
	for i := 1; i <= n; i++ {
		rows = append(rows, member{Group: group, User: i, Online: i%2 == 0})
	}
	return db.WithContext(ctx).CreateInBatches(&rows, 100).Error
}
