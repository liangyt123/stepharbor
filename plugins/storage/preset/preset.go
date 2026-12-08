// Package preset provides ready-to-use application configurations.
package preset

import (
	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/plugins/codec/record"
	appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	redisqueue "github.com/liangyt123/stepharbor/plugins/storage/redis"
	"github.com/liangyt123/stepharbor/src/codec"
)

// Option modifies the application configuration before Open.
type Option func(*stepharbor.Config)

// New combines a storage adapter with the selected application policies.
// The record codec defaults to the standard versioned MessagePack envelope.
func New(storage stepharbor.Storage, options ...Option) stepharbor.Config {
	cfg := stepharbor.Config{Storage: storage, RecordCodec: record.RecordOptions{}}
	for _, option := range options {
		if option != nil {
			option(&cfg)
		}
	}
	return cfg
}

func Memory(options ...Option) stepharbor.Config {
	return New(appstorage.Memory(), options...)
}

func SQLite(path string, options ...Option) stepharbor.Config {
	return New(appstorage.SQLite(path), options...)
}

func SQL(adapter gormqueue.Store, prefix string, options ...Option) stepharbor.Config {
	return New(appstorage.SQL(adapter, prefix), options...)
}

func Redis(adapter redisqueue.Store, options ...Option) stepharbor.Config {
	return New(appstorage.Redis(adapter), options...)
}

func WithWorkers(n int) Option {
	return func(cfg *stepharbor.Config) { cfg.Workers = n }
}

func WithCodec(value codec.RecordCodec) Option {
	return func(cfg *stepharbor.Config) { cfg.RecordCodec = value }
}
