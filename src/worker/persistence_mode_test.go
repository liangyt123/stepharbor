package worker

import (
	"context"
	"testing"
	"time"

	"stepharbor/src/queue"
)

type continuationModeStore struct{ queue.Store }

func (continuationModeStore) SupportsContinuation() bool { return true }
func (continuationModeStore) Advance(context.Context, queue.Job, queue.Transition, time.Duration) (queue.Job, error) {
	return queue.Job{}, nil
}
func TestPersistenceModeDefaultsAndOverrides(t *testing.T) {
	for _, tc := range []struct {
		name       string
		store      queue.Store
		mode       PersistenceMode
		size, want int
		fail       bool
	}{
		{"continuation-auto", continuationModeStore{}, PersistenceAuto, 0, 1, false},
		{"non-continuation-auto", &laneStore{}, PersistenceAuto, 0, 8, false},
		{"explicit-batch", continuationModeStore{}, PersistenceAuto, 4, 4, false},
		{"batch-mode", continuationModeStore{}, PersistenceBatching, 0, 8, false},
		{"direct-mode", &laneStore{}, PersistenceDirect, 0, 1, false},
		{"conflict", &laneStore{}, PersistenceDirect, 4, 0, true},
		{"invalid", &laneStore{}, "unknown", 0, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, err := New(Config{Store: tc.store, Kind: "test", Version: "1", Concurrency: 8, PersistenceMode: tc.mode, ApplyBatch: tc.size, Handler: func(context.Context, queue.Job) (queue.Transition, error) {
				return queue.Transition{Complete: true}, nil
			}})
			if tc.fail {
				if err == nil {
					t.Fatal("expected validation error")
				}
				return
			}
			if err != nil || w.cfg.ApplyBatch != tc.want {
				t.Fatalf("worker=%+v err=%v want=%d", w, err, tc.want)
			}
		})
	}
}

func TestPerformanceProfilesAndLegacyTuning(t *testing.T) {
	for _, tc := range []struct {
		name  string
		store queue.Store
		cfg   Config
		want  int
		fail  bool
	}{
		{"omitted", continuationModeStore{}, Config{}, 1, false},
		{"auto", continuationModeStore{}, Config{Performance: Auto}, 1, false},
		{"auto-non-continuation", &laneStore{}, Config{Performance: Auto}, 8, false},
		{"latency", &laneStore{}, Config{Performance: Latency}, 1, false},
		{"throughput", continuationModeStore{}, Config{Performance: Throughput}, 8, false},
		{"throughput-advanced", continuationModeStore{}, Config{Performance: Throughput, ApplyBatch: 4}, 4, false},
		{"legacy-batch-size", continuationModeStore{}, Config{ApplyBatch: 4}, 4, false},
		{"legacy-delay", continuationModeStore{}, Config{ApplyDelay: time.Millisecond}, 8, false},
		{"legacy-adaptive", continuationModeStore{}, Config{AdaptiveApply: true}, 8, false},
		{"legacy-shards", continuationModeStore{}, Config{PersistenceShards: 2}, 8, false},
		{"legacy-disable-advance", continuationModeStore{}, Config{DisableBatchAdvance: true}, 8, false},
		{"latency-size-conflict", &laneStore{}, Config{Performance: Latency, ApplyBatch: 4}, 0, true},
		{"latency-shards-conflict", &laneStore{}, Config{Performance: Latency, PersistenceShards: 2}, 0, true},
		{"throughput-disabled", &laneStore{}, Config{Performance: Throughput, ApplyBatch: 1}, 0, true},
		{"mixed-entries", &laneStore{}, Config{Performance: Auto, PersistenceMode: PersistenceBatching}, 0, true},
		{"unknown", &laneStore{}, Config{Performance: "unknown"}, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := tc.cfg
			cfg.Store, cfg.Kind, cfg.Version, cfg.Concurrency = tc.store, "test", "1", 8
			cfg.Handler = func(context.Context, queue.Job) (queue.Transition, error) {
				return queue.Transition{Complete: true}, nil
			}
			w, err := New(cfg)
			if tc.fail {
				if err == nil {
					t.Fatal("expected conflict or validation error")
				}
				return
			}
			if err != nil || w.cfg.ApplyBatch != tc.want {
				t.Fatalf("worker=%+v err=%v want=%d", w, err, tc.want)
			}
		})
	}
}

func TestAutomaticPersistenceOnlyWithoutOverrides(t *testing.T) {
	for _, tc := range []struct {
		cfg  Config
		want bool
	}{
		{Config{}, true},
		{Config{Performance: Auto}, true},
		{Config{Performance: Latency}, false},
		{Config{Performance: Throughput}, false},
		{Config{ApplyBatch: 4}, false},
		{Config{ApplyDelay: time.Millisecond}, false},
		{Config{AdaptiveApply: true}, false},
		{Config{PersistenceMode: PersistenceBatching}, false},
	} {
		cfg := tc.cfg
		cfg.Store = &laneStore{}
		cfg.Concurrency = 8
		if got := automaticPersistence(cfg); got != tc.want {
			t.Fatalf("cfg=%+v auto=%t want=%t", cfg, got, tc.want)
		}
	}
}
