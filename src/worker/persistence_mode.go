package worker

import (
	"errors"

	"stepharbor/src/queue"
)

// PersistenceMode selects the measured scheduling policy at worker creation.
// Auto favors low-latency direct commits for stores with durable continuation;
// independent batched operations remain available by explicit opt-in.
// No SQL dialect check or runtime switching of transaction semantics is used.
type PersistenceMode string

const (
	PersistenceAuto PersistenceMode = ""
	PersistenceDirect PersistenceMode = "direct"
	PersistenceBatching PersistenceMode = "batch"
)

func normalizePersistence(cfg *Config)error{
	switch cfg.PersistenceMode{
	case PersistenceAuto:
		if cfg.ApplyBatch!=0{return nil}
		if store,ok:=cfg.Store.(queue.ContinuationStore);ok&&store.SupportsContinuation(){
			cfg.ApplyBatch=1
		}else{
			cfg.ApplyBatch=min(16,cfg.Concurrency)
		}
	case PersistenceDirect:
		if cfg.ApplyBatch<0||cfg.ApplyBatch>1{return errors.New("worker: direct persistence conflicts with apply batch")}
		cfg.ApplyBatch=1
	case PersistenceBatching:
		if cfg.ApplyBatch==0{cfg.ApplyBatch=min(16,cfg.Concurrency)}
	default:return errors.New("worker: invalid persistence mode")
	}
	return nil
}
