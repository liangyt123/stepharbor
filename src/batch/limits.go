package batch

import "time"

// Limits bounds an explicitly configured processor. Zero limits leave that
// dimension unchanged. This does not fill defaults or change zero wait.
type Limits struct {
	Workers  int
	Capacity int
	MaxSize  int
	MaxWait  time.Duration
}

func (cfg ProcessorConfig) Bounded(l Limits) ProcessorConfig {
	if l.Workers > 0 {
		cfg.Workers = lower(cfg.Workers, l.Workers)
	}
	if l.Capacity > 0 {
		cfg.Capacity = lower(cfg.Capacity, l.Capacity)
	}
	if l.MaxSize > 0 {
		cfg.MaxSize = lower(cfg.MaxSize, l.MaxSize)
	}
	if l.MaxWait > 0 {
		cfg.MaxWait = lower(cfg.MaxWait, l.MaxWait)
	}
	workers := cfg.Workers
	if workers == 0 {
		workers = 1
	}
	cfg.Shards = lower(lower(cfg.Shards, workers), cfg.Capacity)
	return cfg
}

func lower[T ~int | ~int64](a, b T) T {
	if a < b {
		return a
	}
	return b
}
