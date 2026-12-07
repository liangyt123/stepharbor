package scenariotest

import (
	"os"
	"testing"

	"github.com/liangyt123/stepharbor/src/worker"
)

// PersistenceVariant changes test configuration only. Production defaults
// remain unchanged until controlled comparisons justify a change.
func PersistenceVariant(t *testing.T, cfg worker.Config) worker.Config {
	t.Helper()
	switch mode := os.Getenv("STEPHARBOR_PERSISTENCE_VARIANT"); mode {
	case "", "current", "gorm":
	case "auto":
		cfg.Performance = worker.Auto
		cfg.ApplyBatch = 0
	case "batch":
		cfg.Performance = worker.Throughput
	case "no-advance":
		cfg.Performance = worker.Throughput
		cfg.DisableBatchAdvance = true
	case "no-effects":
		cfg.Performance = worker.Throughput
		cfg.DisableBatchEffects = true
	case "direct":
		cfg.Performance = worker.Latency
		cfg.ApplyBatch = 1
	case "shards":
		cfg.Performance = worker.Throughput
		cfg.PersistenceShards = 2
	case "hybrid":
		cfg.Performance = worker.Throughput
		cfg.AdaptiveAdvance = true
		cfg.AdaptiveApply = true
	default:
		t.Fatalf("unknown persistence variant %q", mode)
	}
	return cfg
}
