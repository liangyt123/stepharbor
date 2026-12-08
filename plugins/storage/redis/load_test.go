package redis

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/worker"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type measuredStore struct {
	Store
	completed atomic.Int64
	mu        sync.Mutex
	latencies []float64
}

func (s *measuredStore) observe(job queue.Job, change queue.Transition, err error) {
	if err != nil || !change.Complete {
		return
	}
	_, stamp, ok := strings.Cut(job.ID, ":")
	if !ok {
		return
	}
	ns, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil {
		return
	}
	ms := float64(time.Since(time.Unix(0, ns))) / float64(time.Millisecond)
	s.mu.Lock()
	s.latencies = append(s.latencies, ms)
	s.mu.Unlock()
	s.completed.Add(1)
}

func (s *measuredStore) Apply(ctx context.Context, job queue.Job, change queue.Transition) error {
	err := s.Store.Apply(ctx, job, change)
	s.observe(job, change, err)
	return err
}

func (s *measuredStore) ApplyBatch(ctx context.Context, items []queue.ApplyItem) []error {
	errs := s.Store.ApplyBatch(ctx, items)
	for i, item := range items {
		s.observe(item.Job, item.Transition, errs[i])
	}
	return errs
}

type loadState struct {
	Data  string
	Count int
}

func loadPlan() (*workflow.Plan[loadState, int], error) {
	step := func(_ context.Context, _ workflow.StepContext, s loadState) (workflow.Outcome[loadState], error) {
		s.Count++
		return workflow.Continue(s), nil
	}
	return workflow.Build(workflow.Spec[loadState, int]{Codec: recordcodec.RecordOptions{}, Name: "load", Version: "1", Start: "a",
		Steps: map[string]workflow.Step[loadState]{
			"a": {ReplaySafe: true, Next: []string{"b"}, Run: step},
			"b": {ReplaySafe: true, Next: []string{"c"}, Run: step},
			"c": {ReplaySafe: true, Run: step},
		},
		Result: func(s loadState) int { return s.Count },
	})
}

func percentile(sorted []float64, p int) float64 {
	if len(sorted) == 0 {
		return 0
	}
	return sorted[(len(sorted)-1)*p/100]
}

// Opt-in paced load, with a bounded producer backlog and acknowledged
// completions. This is a synthetic three-step pure-Go workflow, not HTTP
// requests or external model calls. Each stage uses its own Redis prefix.
func TestRedisWorkflowLoad(t *testing.T) {
	if os.Getenv("STEPHARBOR_LOAD_TEST") != "1" {
		t.Skip("opt-in load test")
	}
	for _, rate := range []int{100, 500, 1000, 2000, 5000} {
		t.Run(fmt.Sprint(rate), func(t *testing.T) {
			measureRedisLoad(t, rate)
		})
	}
}

func measureRedisLoad(t *testing.T, rate int) {
	store := &measuredStore{Store: batchTestStore(t)}
	plan, err := loadPlan()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	var workerErrors atomic.Int64
	w, err := plan.NewWorker(store, store, scenariotest.PersistenceVariant(t, worker.Config{
		Concurrency: 12,
		Poll:        20 * time.Millisecond,
		OnError:     func(error) { workerErrors.Add(1) }, Persistence: worker.PersistencePolicy{ApplyBatch: 12}, Scheduling: worker.SchedulingPolicy{ClaimBatch: 12,
			PollMin: time.Millisecond},
	}))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); w.Run(ctx) }()
	defer func() { cancel(); <-done }()

	const duration = 3 * time.Second
	const tick = 10 * time.Millisecond
	const maxBacklog = 4096
	const workers = 12
	slots := int(duration / tick)
	perTick := rate / 100
	target := rate * int(duration/time.Second)
	enqueued, rejected, peakBacklog := 0, 0, 0
	state := loadState{Data: strings.Repeat("workflow-state-", 128)}
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	var peakHeap atomic.Uint64
	peakHeap.Store(memory.HeapAlloc)
	samplingDone := make(chan struct{})
	go func() {
		defer close(samplingDone)
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				if m.HeapAlloc > peakHeap.Load() {
					peakHeap.Store(m.HeapAlloc)
				}
			}
		}
	}()
	defer func() { cancel(); <-samplingDone }()
	start := time.Now()
	deadline := start.Add(duration)
	for slot := 0; slot < slots; slot++ {
		due := start.Add(time.Duration(slot) * tick)
		if wait := time.Until(due); wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				t.Fatal(ctx.Err())
			case <-timer.C:
			}
		}
		if !time.Now().Before(deadline) {
			break
		}
		pending := enqueued - int(store.completed.Load())
		count := min(perTick, max(0, maxBacklog-pending))
		rejected += perTick - count
		if count == 0 {
			continue
		}
		stamp := time.Now().UnixNano()
		err = store.Transact(ctx, func(tx queue.Transaction) error {
			for j := 0; j < count; j++ {
				id := fmt.Sprintf("%d:%d", enqueued+j, stamp)
				if err := plan.Enqueue(ctx, store, tx, id, "benchmark", state, time.Now()); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		enqueued += count
		peakBacklog = max(peakBacklog, pending+count)
	}
	if wait := time.Until(deadline); wait > 0 {
		time.Sleep(wait)
	}
	completedAtEnd := int(store.completed.Load())
	offerSeconds := time.Since(start).Seconds()
	drainDeadline := time.Now().Add(10 * time.Second)
	for int(store.completed.Load()) < enqueued && time.Now().Before(drainDeadline) && ctx.Err() == nil {
		time.Sleep(5 * time.Millisecond)
	}
	completed := int(store.completed.Load())
	elapsed := time.Since(start).Seconds()
	cancel()
	<-done
	<-samplingDone
	store.mu.Lock()
	sort.Float64s(store.latencies)
	p50, p95, p99 := percentile(store.latencies, 50), percentile(store.latencies, 95), percentile(store.latencies, 99)
	store.mu.Unlock()
	report := map[string]any{
		"target_jobs_per_second": rate, "scheduled": target, "enqueued": enqueued,
		"rejected_backpressure": rejected, "missed_schedule": target - enqueued - rejected,
		"completed_during_offer": completedAtEnd, "completed_after_drain": completed,
		"offer_seconds": offerSeconds, "completed_per_second_during_offer": float64(completedAtEnd) / offerSeconds,
		"completed_per_second_including_drain": float64(completed) / elapsed,
		"p50_ms":                               p50, "p95_ms": p95, "p99_ms": p99,
		"peak_backlog_upper_bound": peakBacklog, "peak_go_heap_bytes": peakHeap.Load(),
		"worker_errors": workerErrors.Load(), "workers": workers,
	}
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("LOAD_REPORT %s", raw)
	if completed != enqueued || workerErrors.Load() != 0 {
		t.Errorf("load did not drain cleanly: enqueued=%d completed=%d worker errors=%d", enqueued, completed, workerErrors.Load())
	}
	if rate == 100 && enqueued < target*9/10 {
		t.Error("baseline producer missed more than 10% of scheduled jobs")
	}
}
