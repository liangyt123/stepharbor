package worker

import (
	"errors"

	"github.com/liangyt123/stepharbor/src/queue"
)

// PerformanceProfile expresses a workload goal, not a SQL dialect or an
// individual batching knob. Auto is the default, including the zero value.
// Auto may explore direct/batched execution of effect-free transitions.
// Explicit profiles and advanced overrides retain fixed scheduling policies.
type PerformanceProfile string

const (
	Auto       PerformanceProfile = "auto"
	Latency    PerformanceProfile = "latency"
	Throughput PerformanceProfile = "throughput"
)

func normalizePersistence(cfg *Config) error {
	switch cfg.Performance {
	case "", Auto:
		if cfg.ApplyBatch != 0 {
			return nil
		}
		if store, ok := cfg.Store.(queue.ContinuationStore); ok && store.SupportsContinuation() && !hasPersistenceOverrides(*cfg) {
			cfg.ApplyBatch = 1
		} else {
			cfg.ApplyBatch = min(16, cfg.Concurrency)
		}
	case Latency:
		if cfg.AdaptiveApply || cfg.AdaptiveAdvance || cfg.PersistenceShards > 1 || cfg.ApplyDelay != 0 || cfg.ApplyBatch < 0 || cfg.ApplyBatch > 1 {
			return errors.New("worker: latency profile conflicts with batch tuning")
		}
		cfg.ApplyBatch = 1
	case Throughput:
		if cfg.ApplyBatch == 1 {
			return errors.New("worker: throughput profile conflicts with disabled batching")
		}
		if cfg.ApplyBatch == 0 {
			cfg.ApplyBatch = min(16, cfg.Concurrency)
		}
	default:
		return errors.New("worker: invalid performance profile")
	}
	return nil
}

// Detect explicit tuning before normalization fills in defaults. Do not
// override advanced controls or explore stores with outbox dispatch semantics.
func automaticPersistence(cfg Config) bool {
	if (cfg.Performance != "" && cfg.Performance != Auto) ||
		cfg.Concurrency < 2 || cfg.Outbox != nil || hasPersistenceOverrides(cfg) {
		return false
	}
	_, ok := cfg.Store.(queue.BatchApplier)
	return ok
}

// hasPersistenceOverrides is evaluated before default values are applied.
func hasPersistenceOverrides(cfg Config) bool {
	return cfg.ApplyBatch != 0 || cfg.ApplyDelay != 0 || cfg.AdaptiveApply ||
		cfg.AdaptiveAdvance || cfg.DisableBatchAdvance || cfg.DisableBatchEffects ||
		cfg.PersistenceShards > 1
}
