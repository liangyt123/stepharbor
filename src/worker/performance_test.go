package worker

import (
	"context"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
)

type continuationModeStore struct{ queue.Store }

func (continuationModeStore) SupportsContinuation() bool { return true }
func (continuationModeStore) Advance(context.Context, queue.Job, queue.Transition, time.Duration) (queue.Job, error) {
	return queue.Job{}, nil
}

func TestPerformanceProfilesAndAdvancedTuning(t *testing.T) {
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
		{"throughput-advanced", continuationModeStore{}, Config{Performance: Throughput, Persistence: PersistencePolicy{ApplyBatch: 4}}, 4, false},
		{"advanced-batch-size", continuationModeStore{}, Config{Persistence: PersistencePolicy{ApplyBatch: 4}}, 4, false},
		{"advanced-delay", continuationModeStore{}, Config{Persistence: PersistencePolicy{ApplyDelay: time.Millisecond}}, 8, false},
		{"advanced-adaptive", continuationModeStore{}, Config{Persistence: PersistencePolicy{AdaptiveApply: true}}, 8, false},
		{"advanced-shards", continuationModeStore{}, Config{Persistence: PersistencePolicy{PersistenceShards: 2}}, 8, false},
		{"advanced-disable-advance", continuationModeStore{}, Config{Persistence: PersistencePolicy{DisableBatchAdvance: true}}, 8, false},
		{"latency-size-conflict", &laneStore{}, Config{Performance: Latency, Persistence: PersistencePolicy{ApplyBatch: 4}}, 0, true},
		{"latency-negative-size", &laneStore{}, Config{Performance: Latency, Persistence: PersistencePolicy{ApplyBatch: -1}}, 0, true},
		{"latency-shards-conflict", &laneStore{}, Config{Performance: Latency, Persistence: PersistencePolicy{PersistenceShards: 2}}, 0, true},
		{"throughput-disabled", &laneStore{}, Config{Performance: Throughput, Persistence: PersistencePolicy{ApplyBatch: 1}}, 0, true},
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
			if err != nil || w.cfg.Persistence.ApplyBatch != tc.want {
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
		{Config{Persistence: PersistencePolicy{ApplyBatch: 4}}, false},
		{Config{Persistence: PersistencePolicy{ApplyDelay: time.Millisecond}}, false},
		{Config{Persistence: PersistencePolicy{AdaptiveApply: true}}, false},
		{Config{Persistence: PersistencePolicy{AdaptiveAdvance: true}}, false},
		{Config{Persistence: PersistencePolicy{DisableBatchAdvance: true}}, false},
		{Config{Persistence: PersistencePolicy{DisableBatchEffects: true}}, false},
		{Config{Persistence: PersistencePolicy{PersistenceShards: 2}}, false},
		{Config{Persistence: PersistencePolicy{PersistenceShards: 1}}, true},
	} {
		cfg := tc.cfg
		cfg.Store = &laneStore{}
		cfg.Concurrency = 8
		if got := automaticPersistence(cfg); got != tc.want {
			t.Fatalf("cfg=%+v auto=%t want=%t", cfg, got, tc.want)
		}
	}
}
