package prometheus

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/worker"
)

func TestPersistenceObservations(t *testing.T) {
	var m Persistence
	observe := ObservePersistence(&m)
	observe(worker.PersistenceBatch{Size: 2, Capacity: 8, Duration: time.Second, QueueWait: 20 * time.Millisecond})
	observe(worker.PersistenceBatch{Advance: true, Direct: true, Size: 1, Capacity: 1, Duration: time.Millisecond})
	observe(worker.PersistenceBatch{Size: 9, Capacity: 8})
	ObservePersistence(nil)(worker.PersistenceBatch{Size: 1, Capacity: 1})
	var out bytes.Buffer
	WritePersistence(&out, "step", &m)
	for _, want := range []string{
		`step_persistence_observed_batches_total{mode="apply",path="batch"} 1`,
		`step_persistence_observed_items_total{mode="apply",path="batch"} 2`,
		`step_persistence_observed_capacity_total{mode="apply",path="batch"} 8`,
		`step_persistence_duration_seconds_total{mode="apply",path="batch"} 1.000000000`,
		`step_persistence_queue_wait_mean_seconds_total{mode="apply",path="batch"} 0.020000000`,
		`step_persistence_observed_batches_total{mode="advance",path="direct"} 1`,
	} {
		if !strings.Contains(out.String(), want+"\n") {
			t.Errorf("missing metric %q", want)
		}
	}
}

func TestPersistenceConcurrent(t *testing.T) {
	var m Persistence
	observe := ObservePersistence(&m)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				observe(worker.PersistenceBatch{Size: 2, Capacity: 4})
				var out bytes.Buffer
				WritePersistence(&out, "step", &m)
			}
		}()
	}
	wg.Wait()
	if got := m.paths[0].batches.Load(); got != 800 {
		t.Fatalf("batches = %d, want 800", got)
	}
	if got := m.paths[0].items.Load(); got != 1600 {
		t.Fatalf("items = %d, want 1600", got)
	}
}

func BenchmarkObservePersistence(b *testing.B) {
	var m Persistence
	observe := ObservePersistence(&m)
	o := worker.PersistenceBatch{Size: 8, Capacity: 16, Duration: time.Millisecond}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		observe(o)
	}
}
