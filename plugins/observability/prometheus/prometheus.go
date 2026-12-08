// Package prometheus provides allocation-free duration recording and text exposition.
package prometheus

import (
	"database/sql"
	"fmt"
	"io"
	"sync/atomic"
	"time"

	"github.com/liangyt123/stepharbor/src/batch"
	"github.com/liangyt123/stepharbor/src/operation"
	"github.com/liangyt123/stepharbor/src/scheduler"
	"github.com/liangyt123/stepharbor/src/worker"
)

var durationBounds = [...]int64{5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000}

type Duration struct {
	count   atomic.Int64
	sumUS   atomic.Int64
	Errors  atomic.Int64
	buckets [len(durationBounds)]atomic.Int64
}

// ObserveWorker adapts runtime worker observations to the stage histogram.
func ObserveWorker(m *Duration) func(worker.Observation) {
	return func(observation worker.Observation) {
		if m == nil {
			return
		}
		m.Observe(observation.Duration)
		if observation.Err != nil {
			m.Errors.Add(1)
		}
	}
}

func ObserveOperation(m *Duration) func(operation.Observation) {
	return func(observation operation.Observation) {
		if m == nil {
			return
		}
		m.Observe(observation.Duration)
		if observation.Err != nil {
			m.Errors.Add(1)
		}
	}
}

func (m *Duration) Observe(d time.Duration) {
	m.count.Add(1)
	m.sumUS.Add(d.Microseconds())
	for i, bound := range durationBounds {
		if d <= time.Duration(bound)*time.Millisecond {
			m.buckets[i].Add(1)
		}
	}
}

// WriteBatch exports processor timings using the established metric schema.
func WriteBatch(out io.Writer, prefix, name string, data *batch.Metrics) {
	for _, counter := range []struct {
		name  string
		value int64
	}{
		{"submitted", data.Submitted.Load()}, {"replies", data.Replies.Load()}, {"cancelled", data.Cancelled.Load()},
		{"batches", data.Batches.Load()}, {"items", data.Items.Load()},
		{"enqueue_us", data.EnqueueUS.Load()}, {"reply_wait_us", data.ReplyWaitUS.Load()},
		{"collect_us", data.CollectUS.Load()}, {"handle_us", data.HandleUS.Load()},
	} {
		fmt.Fprintf(out, "%s_batch_timing_%s_total{batch=%q} %d\n", prefix, counter.name, name, counter.value)
	}
}

// WriteDuration exports cumulative millisecond buckets and handler errors.
func WriteDuration(out io.Writer, prefix, name string, m *Duration) {
	for i, bound := range durationBounds {
		fmt.Fprintf(out, "%s_worker_stage_ms_bucket{stage=%q,le=%q} %d\n", prefix, name, fmt.Sprint(bound), m.buckets[i].Load())
	}
	count := m.count.Load()
	fmt.Fprintf(out, "%s_worker_stage_ms_bucket{stage=%q,le=\"+Inf\"} %d\n", prefix, name, count)
	fmt.Fprintf(out, "%s_worker_stage_ms_count{stage=%q} %d\n", prefix, name, count)
	fmt.Fprintf(out, "%s_worker_stage_ms_sum{stage=%q} %.3f\n", prefix, name, float64(m.sumUS.Load())/1000)
	fmt.Fprintf(out, "%s_worker_handle_errors_total{stage=%q} %d\n", prefix, name, m.Errors.Load())
}

func WriteDB(out io.Writer, prefix string, stats sql.DBStats) {
	fmt.Fprintf(out, "%s_worker_db_open %d\n", prefix, stats.OpenConnections)
	fmt.Fprintf(out, "%s_worker_db_in_use %d\n", prefix, stats.InUse)
	fmt.Fprintf(out, "%s_worker_db_idle %d\n", prefix, stats.Idle)
	fmt.Fprintf(out, "%s_worker_db_wait_total %d\n", prefix, stats.WaitCount)
	fmt.Fprintf(out, "%s_worker_db_wait_seconds_total %.6f\n", prefix, stats.WaitDuration.Seconds())
	fmt.Fprintf(out, "%s_worker_db_max_idle_closed_total %d\n", prefix, stats.MaxIdleClosed)
}

func WriteResources(out io.Writer, prefix string, stats scheduler.ResourceStats) {
	fmt.Fprintf(out, "%s_io_limit %d\n", prefix, stats.NetworkLimit)
	fmt.Fprintf(out, "%s_io_inflight %d\n", prefix, stats.NetworkUsed)
	fmt.Fprintf(out, "%s_io_peak_inflight %d\n", prefix, stats.NetworkPeak)
	fmt.Fprintf(out, "%s_io_calls_total %d\n", prefix, stats.NetworkCalls)
	fmt.Fprintf(out, "%s_io_wait_seconds_total %.6f\n", prefix, stats.NetworkWait.Seconds())
	fmt.Fprintf(out, "%s_io_network_seconds_total %.6f\n", prefix, stats.NetworkTime.Seconds())
	fmt.Fprintf(out, "%s_io_cpu_wait_seconds_total %.6f\n", prefix, stats.CPUWait.Seconds())
	fmt.Fprintf(out, "%s_cpu_wait_seconds_total{kind=\"fresh\"} %.6f\n", prefix, stats.FreshCPUWait.Seconds())
	fmt.Fprintf(out, "%s_cpu_wait_seconds_total{kind=\"resume\"} %.6f\n", prefix, stats.ResumeCPUWait.Seconds())
	fmt.Fprintf(out, "%s_cpu_acquires_total{kind=\"fresh\"} %d\n", prefix, stats.FreshCPUAcquires)
	fmt.Fprintf(out, "%s_cpu_acquires_total{kind=\"resume\"} %d\n", prefix, stats.ResumeCPUAcquires)
	if stats.CPUSharded {
		fmt.Fprintf(out, "%s_cpu_shards_enabled 1\n", prefix)
	} else {
		fmt.Fprintf(out, "%s_cpu_shards_enabled 0\n", prefix)
	}
	fmt.Fprintf(out, "%s_cpu_continuations_enabled 0\n%s_cpu_used %d\n", prefix, prefix, stats.CPUUsed)
	fmt.Fprintf(out, "%s_io_db_slots %d\n", prefix, stats.DatabaseLimit)
	fmt.Fprintf(out, "%s_io_db_calls_total %d\n", prefix, stats.DatabaseCalls)
	fmt.Fprintf(out, "%s_io_db_slot_wait_seconds_total %.6f\n", prefix, stats.DatabaseWait.Seconds())
	fmt.Fprintf(out, "%s_io_db_service_seconds_total %.6f\n", prefix, stats.DatabaseTime.Seconds())
	fmt.Fprintf(out, "%s_io_live_slots_used %d\n", prefix, stats.LiveUsed)
	fmt.Fprintf(out, "%s_io_live_limit %d\n", prefix, stats.LiveLimit)
	for _, phase := range stats.Phases {
		fmt.Fprintf(out, "%s_live_phase_current{phase=%q} %d\n", prefix, phase.Phase, phase.Current)
		fmt.Fprintf(out, "%s_live_phase_seconds_total{phase=%q} %.6f\n", prefix, phase.Phase, phase.Time.Seconds())
	}
	fmt.Fprintf(out, "%s_io_cpu_slots_used %d\n", prefix, stats.CPUUsed)
}

func WriteLane(out io.Writer, prefix, stage string, lanes *scheduler.Lanes[string]) {
	lane := lanes.Snapshot(stage)
	fmt.Fprintf(out, "%s_model_%s_limit %d\n", prefix, stage, lane.Limit)
	fmt.Fprintf(out, "%s_model_%s_inflight %d\n", prefix, stage, lane.InFlight)
	fmt.Fprintf(out, "%s_model_%s_peak %d\n", prefix, stage, lane.Peak)
	fmt.Fprintf(out, "%s_model_%s_calls_total %d\n", prefix, stage, lane.Calls)
	fmt.Fprintf(out, "%s_model_%s_wait_seconds_total %.6f\n", prefix, stage, lane.Wait.Seconds())
	fmt.Fprintf(out, "%s_model_%s_backpressure_total %d\n", prefix, stage, lane.Backpressure)
	fmt.Fprintf(out, "%s_model_%s_borrowed_total %d\n", prefix, stage, lane.Borrowed)
}
