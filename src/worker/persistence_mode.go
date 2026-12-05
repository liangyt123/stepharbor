package worker

import (
	"errors"

	"stepharbor/src/queue"
)

// PerformanceProfile expresses a workload goal, not a SQL dialect or an
// individual batching knob. Auto is the default, including the zero value.
// The current profiles select a stable policy at construction; they do not
// dynamically change transaction semantics while jobs are running.
type PerformanceProfile string

const (
	Auto       PerformanceProfile = "auto"
	Latency    PerformanceProfile = "latency"
	Throughput PerformanceProfile = "throughput"
)

// PersistenceMode selects a legacy scheduling policy.
// Deprecated: configure Config.Performance instead.
type PersistenceMode string

const (
	PersistenceAuto PersistenceMode = ""
	PersistenceDirect PersistenceMode = "direct"
	PersistenceBatching PersistenceMode = "batch"
)

func normalizePersistence(cfg *Config)error{
	mode:=cfg.PersistenceMode
	if cfg.Performance!="" {
		if mode!=PersistenceAuto{return errors.New("worker: choose Performance or legacy PersistenceMode, not both")}
		switch cfg.Performance{
		case Auto: mode=PersistenceAuto
		case Latency:
			mode=PersistenceDirect
			if cfg.AdaptiveApply||cfg.AdaptiveAdvance||cfg.PersistenceShards>1||cfg.ApplyDelay!=0{
				return errors.New("worker: latency profile conflicts with batch tuning")
			}
		case Throughput:
			mode=PersistenceBatching
			if cfg.ApplyBatch==1{return errors.New("worker: throughput profile conflicts with disabled batching")}
		default:return errors.New("worker: invalid performance profile")
		}
	}
	switch mode{
	case PersistenceAuto:
		if cfg.ApplyBatch!=0{return nil}
		// Explicit legacy tuning controls must not silently become no-ops
		// after the direct-first default introduced for continuation stores.
		tuned:=cfg.ApplyDelay!=0||cfg.AdaptiveApply||cfg.AdaptiveAdvance||
			cfg.DisableBatchAdvance||cfg.DisableBatchEffects||cfg.PersistenceShards>1
		if store,ok:=cfg.Store.(queue.ContinuationStore);ok&&store.SupportsContinuation()&&!tuned{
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
