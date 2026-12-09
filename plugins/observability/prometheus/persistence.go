package prometheus

import (
	"fmt"
	"io"
	"sync/atomic"

	"github.com/liangyt123/stepharbor/src/worker"
)

// Persistence records observed persistence batches, not committed job outcomes.
// The zero value is ready to use. Labels are restricted to fixed mode/path pairs.
type Persistence struct {
	paths [4]persistenceCounters
}

type persistenceCounters struct {
	batches, items, capacity, durationNS, queueWaitNS atomic.Int64
}

// ObservePersistence adapts the worker persistence timing hook. A nil target
// is a no-op. Recording does not allocate, block on I/O or retain job data.
func ObservePersistence(m *Persistence) func(worker.PersistenceBatch) {
	return func(o worker.PersistenceBatch) {
		if m == nil || o.Size <= 0 || o.Capacity < o.Size || o.Duration < 0 || o.QueueWait < 0 {
			return
		}
		index := 0
		if o.Advance {
			index += 2
		}
		if o.Direct {
			index++
		}
		p := &m.paths[index]
		p.items.Add(int64(o.Size))
		p.capacity.Add(int64(o.Capacity))
		p.durationNS.Add(o.Duration.Nanoseconds())
		p.queueWaitNS.Add(o.QueueWait.Nanoseconds())
		p.batches.Add(1)
	}
}

// WritePersistence exposes cumulative timing and fill counters. Queue wait is
// the sum of reported per-batch mean item waits, not the sum of item waits.
// Concurrent scrapes are approximate snapshots. Prefix must be a fixed valid
// Prometheus metric name prefix chosen by the application.
func WritePersistence(out io.Writer, prefix string, m *Persistence) {
	if m == nil {
		return
	}
	for i := range m.paths {
		mode, path := "apply", "batch"
		if i&2 != 0 {
			mode = "advance"
		}
		if i&1 != 0 {
			path = "direct"
		}
		p := &m.paths[i]
		labels := fmt.Sprintf("{mode=%q,path=%q}", mode, path)
		fmt.Fprintf(out, "%s_persistence_observed_batches_total%s %d\n", prefix, labels, p.batches.Load())
		fmt.Fprintf(out, "%s_persistence_observed_items_total%s %d\n", prefix, labels, p.items.Load())
		fmt.Fprintf(out, "%s_persistence_observed_capacity_total%s %d\n", prefix, labels, p.capacity.Load())
		fmt.Fprintf(out, "%s_persistence_duration_seconds_total%s %.9f\n", prefix, labels, float64(p.durationNS.Load())/1e9)
		fmt.Fprintf(out, "%s_persistence_queue_wait_mean_seconds_total%s %.9f\n", prefix, labels, float64(p.queueWaitNS.Load())/1e9)
	}
}
