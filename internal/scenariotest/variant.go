package scenariotest

import(
	"os"
	"testing"

	"stepharbor/src/worker"
)

// PersistenceVariant changes test configuration only. Production defaults
// remain unchanged until controlled comparisons justify a change.
func PersistenceVariant(t *testing.T,cfg worker.Config)worker.Config{
	t.Helper()
	switch mode:=os.Getenv("STEPHARBOR_PERSISTENCE_VARIANT");mode{
	case "", "current", "gorm":
	case "batch":cfg.PersistenceMode=worker.PersistenceBatching
	case "no-advance":cfg.PersistenceMode=worker.PersistenceBatching;cfg.DisableBatchAdvance=true
	case "no-effects":cfg.PersistenceMode=worker.PersistenceBatching;cfg.DisableBatchEffects=true
	case "direct":cfg.PersistenceMode=worker.PersistenceDirect;cfg.ApplyBatch=1
	case "shards":cfg.PersistenceMode=worker.PersistenceBatching;cfg.PersistenceShards=2
	case "hybrid":cfg.PersistenceMode=worker.PersistenceBatching;cfg.AdaptiveAdvance=true;cfg.AdaptiveApply=true
	default:t.Fatalf("unknown persistence variant %q",mode)
	}
	return cfg
}
