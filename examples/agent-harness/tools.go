package main

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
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

func toolOutput(a Action) (string, error) {
	switch a.Kind {
	case "lookup":
		return "research: " + a.Input, nil
	case "publish":
		return "published: " + a.Input, nil
	default:
		return "", errors.New("unknown tool")
	}
}

func (t SQLTool) Execute(ctx context.Context, key string, a Action) (string, error) {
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

type RedisTool struct {
	Client *redis.Client
	Prefix string
}

var toolScript = redis.NewScript(`
local existing=redis.call('HGET',KEYS[1],ARGV[1])
if existing then
 local old=cjson.decode(existing)
 if old.input~=ARGV[2] then return redis.error_reply('TOOL_CONFLICT') end
 return old.output
end
redis.call('HSET',KEYS[1],ARGV[1],cjson.encode({input=ARGV[2],output=ARGV[3]}))
return ARGV[3]
`)

func (t RedisTool) Execute(ctx context.Context, key string, a Action) (string, error) {
	input, err := json.Marshal(a)
	if err != nil {
		return "", err
	}
	out, err := toolOutput(a)
	if err != nil {
		return "", err
	}
	return toolScript.Run(ctx, t.Client, []string{t.Prefix + ":tool-receipts"}, key, string(input), out).Text()
}
