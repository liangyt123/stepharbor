package main

import (
	"context"
	"encoding/json"
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/liangyt123/stepharbor/plugins/harness"
)

// The ledger IS the mock tool side effect. This demonstrates a durable
// idempotent tool service, not exactly-once execution of arbitrary external APIs.
type toolReceipt struct {
	Key    string `gorm:"primaryKey;size:200"`
	Input  string `gorm:"type:text;not null"`
	Output string `gorm:"type:text;not null"`
}

func (toolReceipt) TableName() string { return "agent_tool_receipts" }

type SQLTool struct{ DB *gorm.DB }

func toolOutput(a harness.Action) (string, error) {
	switch a.Kind {
	case "lookup":
		return "research: " + a.Input, nil
	case "publish":
		return "published: " + a.Input, nil
	default:
		return "", errors.New("unknown tool")
	}
}

func (t SQLTool) Execute(ctx context.Context, key string, a harness.Action) (string, error) {
	input, err := json.Marshal(a)
	if err != nil {
		return "", err
	}
	out, err := toolOutput(a)
	if err != nil {
		return "", err
	}
	row := toolReceipt{Key: key, Input: string(input), Output: out}
	err = t.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
			return err
		}
		var saved toolReceipt
		if err := tx.Where(map[string]any{"key": key}).Take(&saved).Error; err != nil {
			return err
		}
		if saved.Input != string(input) {
			return errors.New("tool idempotency conflict")
		}
		out = saved.Output
		return nil
	})
	return out, err
}
