package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/liangyt123/stepharbor"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/workflow"
)

const shardSize = 500
const maxMembers = 10000

func shardCount(members int) int {
	count := members / shardSize
	if members%shardSize != 0 {
		count++
	}
	return count
}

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
func bindChat(app *stepharbor.App, store *chatStore) (*stepharbor.Handle[fanout, stepharbor.FanOutResult[fanout]], error) {
	child, err := workflow.Flow(recordcodec.RecordOptions{}, "chat-shard", "1", func(s shard) receipt { return s.Result },
		workflow.Do("deliver", func(ctx context.Context, s shard) (workflow.Outcome[shard], error) {
			var users []member
			if err := store.db.WithContext(ctx).Where("`group` = ? AND user BETWEEN ? AND ?", s.Message.Group, s.First, s.Last).Order("user").Find(&users).Error; err != nil {
				return workflow.Outcome[shard]{}, err
			}
			expected := s.Last - s.First + 1
			if len(users) != expected {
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
			return workflow.Complete(s, workflow.GroupedEffectOption(commitDeliveries(rows))), nil
		}),
	)
	if err != nil {
		return nil, err
	}
	split := func(ctx context.Context, s fanout) ([]shard, error) {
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
		n := shardCount(s.Members)
		out := make([]shard, 0, n)
		for first := 1; first <= s.Members; first += shardSize {
			end := first + shardSize - 1
			last := min(end, s.Members)
			out = append(out, shard{Message: s.Message, First: first, Last: last})
		}
		return out, nil
	}
	collect := func(_ context.Context, s fanout, rows []receipt) (fanout, error) {
		expected := shardCount(s.Members)
		if len(rows) != expected {
			return s, errors.New("incomplete fan-out")
		}
		// Validate every joined child, including its expected range.
		for i, r := range rows {
			first := i * shardSize
			first++
			end := first + shardSize - 1
			last := min(end, s.Members)
			capacity := last - first + 1
			if r.First != first || r.Last != last || r.Online < 0 || r.Online > capacity {
				return s, fmt.Errorf("invalid shard receipt %d", i)
			}
			s.Online += r.Online
		}
		s.Shards = len(rows)
		s.Done = true
		return s, nil
	}
	return stepharbor.FanOut(app, "group-chat", "1", 20, 30*time.Second, split, child, collect)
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
	return db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(&rows, 100).Error
}
