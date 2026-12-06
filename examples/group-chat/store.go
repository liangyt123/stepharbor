// Package main demonstrates bounded fan-out for durable group messaging.
package main

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"stepharbor/src/queue"
)

// Store one message body per group sequence, not one copy per recipient.
type message struct {
	Group string `gorm:"primaryKey"`
	Seq   int64  `gorm:"primaryKey;autoIncrement:false"`
	ID    string `gorm:"uniqueIndex"`
	From  int
	Body  string
}

type member struct {
	Group  string `gorm:"primaryKey"`
	User   int    `gorm:"primaryKey;autoIncrement:false"`
	Online bool
}

// Each delivery receipt is a durable notification intent, not proof that a
// device received or read the message.
type delivery struct {
	MessageID string `gorm:"primaryKey"`
	User      int    `gorm:"primaryKey;autoIncrement:false"`
	Group     string
	Seq       int64
}

type chatStore struct {
	db *gorm.DB
	mu sync.Mutex
}

// Accept messages in group order and reject a conflicting reuse of a client ID.
// This demo serializes admission in one process; a distributed service needs
// database-backed sequence allocation and membership versioning.
func (s *chatStore) accept(ctx context.Context, m message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m.Group == "" || m.ID == "" || m.Seq <= 0 || m.From <= 0 || len(m.Body) == 0 || len(m.Body) > 4096 {
		return errors.New("invalid message")
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var old message
		err := tx.First(&old, "id = ?", m.ID).Error
		if err == nil {
			if old != m {
				return errors.New("conflicting message identity")
			}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var sender member
		if err := tx.First(&sender, " `group` = ? AND user = ?", m.Group, m.From).Error; err != nil {
			return err
		}
		var last int64
		if err := tx.Model(&message{}).Where("`group` = ?", m.Group).Select("COALESCE(MAX(seq), 0)").Scan(&last).Error; err != nil {
			return err
		}
		if last+1 != m.Seq {
			return fmt.Errorf("expected group sequence %d", last+1)
		}
		return tx.Create(&m).Error
	})
}

// Batch writes share the fenced terminal transaction of a child task.
// Duplicate fan-out attempts cannot create duplicate notification intents.
var commitDeliveries = queue.NewEffectGroup(func(tx queue.Transaction, batches [][]delivery) error {
	db, ok := tx.(*gorm.DB)
	if !ok {
		return errors.New("group delivery requires SQL")
	}
	for _, rows := range batches {
		if len(rows) == 0 {
			continue
		}
		if err := db.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(&rows, 100).Error; err != nil {
			return err
		}
	}
	return nil
})

// Offline members read the shared history in sequence order with a bounded page.
// Membership is checked before exposing history. This fixture uses static
// membership; production must define join/leave visibility boundaries.
func (s *chatStore) history(ctx context.Context, group string, user int, after int64, limit int) ([]message, error) {
	if limit < 1 || limit > 100 || after < 0 {
		return nil, errors.New("invalid history page")
	}
	var who member
	if err := s.db.WithContext(ctx).First(&who, "`group` = ? AND user = ?", group, user).Error; err != nil {
		return nil, err
	}
	var rows []message
	err := s.db.WithContext(ctx).Where("`group` = ? AND seq > ?", group, after).Order("seq").Limit(limit).Find(&rows).Error
	return rows, err
}
