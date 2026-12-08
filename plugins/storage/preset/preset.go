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

// Configure fills the default codec only if the caller did not supply one.
// It does not replace storage, workers or any explicitly selected policy.
func Configure(cfg stepharbor.Config, options ...Option) stepharbor.Config {
	if cfg.RecordCodec == nil {
		cfg.RecordCodec = record.RecordOptions{}
	}
	for _, option := range options {
		if option != nil {
			option(&cfg)
		}
	}
	return cfg
}

// Custom composes any storage adapter, including third-party implementations.
func Custom(storage stepharbor.Storage, options ...Option) stepharbor.Config {
	return Configure(stepharbor.Config{Storage: storage}, options...)
}

func Memory(options ...Option) stepharbor.Config {
	return Custom(appstorage.Memory(), options...)
}

func SQLite(path string, options ...Option) stepharbor.Config {
	return Custom(appstorage.SQLite(path), options...)
}

func SQL(adapter gormqueue.Store, prefix string, options ...Option) stepharbor.Config {
	return Custom(appstorage.SQL(adapter, prefix), options...)
}

func Redis(adapter redisqueue.Store, options ...Option) stepharbor.Config {
	return Custom(appstorage.Redis(adapter), options...)
}

func WithWorkers(n int) Option {
	return func(cfg *stepharbor.Config) { cfg.Workers = n }
}

func WithCodec(value codec.RecordCodec) Option {
	return func(cfg *stepharbor.Config) { cfg.RecordCodec = value }
}
