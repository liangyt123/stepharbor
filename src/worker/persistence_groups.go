package worker

import "time"

// PersistenceBatch describes an actual adapter dispatch, not the number of
// collected submissions. ObservePersistence runs on dispatchers or direct commit workers and must
// be non-blocking, concurrency-safe, and must not call back into the worker.
type PersistenceBatch struct {
	Advance, Direct bool
	Size, Capacity  int
	Duration        time.Duration
	QueueWait       time.Duration // mean per-item queue residence before adapter dispatch
}

// Group independent operations stably by lease (zero means Apply). Never
// reorder a collection containing repeated identities or wait/effect
// ordering barriers. Worker collection is bounded by ApplyBatch.
func groupPersistenceCalls(dst, calls []applyCall) []applyCall {
	if len(calls) < 3 {
		return append(dst, calls...)
	}
	for i, c := range calls {
		t := c.item.Transition
		if t.Wait != nil || t.Effect != nil && !t.BatchEffect {
			return append(dst, calls...)
		}
		for j := 0; j < i; j++ {
			if calls[j].item.Job.ID == c.item.Job.ID {
				return append(dst, calls...)
			}
		}
	}
	for i, c := range calls {
		seen := false
		for j := 0; j < i; j++ {
			if calls[j].lease == c.lease {
				seen = true
				break
			}
		}
		if seen {
			continue
		}
		for _, other := range calls[i:] {
			if other.lease == c.lease {
				dst = append(dst, other)
			}
		}
	}
	return dst
}
