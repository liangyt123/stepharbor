package queue

import "sync"

// Wakeup is an optional in-process, coalescing broadcast hint. The zero
// value is ready to use. Subscribe before checking the durable queue to
// avoid missing a commit that occurs between the check and the idle wait.
// Hints have no durability or delivery guarantee across processes.
type Wakeup struct {
	mu      sync.Mutex
	signal  chan struct{}
	results map[string]*resultWaiters
}

func (w *Wakeup) ReadySignal() <-chan struct{} {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.signal == nil {
		w.signal = make(chan struct{})
	}
	return w.signal
}

func (w *Wakeup) Notify() {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.notifyReadyLocked()
}

func (w *Wakeup) notifyReadyLocked() {
	if w.signal != nil {
		close(w.signal)
		w.signal = nil
	}
}

// ReadySource exposes an in-process wakeup hint to a worker. A nil channel
// disables hints; polling remains the correctness and deadline fallback.
type ReadySource interface {
	ReadySignal() <-chan struct{}
}

// RoutedReadySource supplies local wakeup hints for a worker's claim route.
// Call signal before each claim and release once when the worker exits.
type RoutedReadySource interface {
	SubscribeReady(kind, version string) (signal func() <-chan struct{}, release func())
}

// ResultSource optionally exposes targeted local result notifications. The
// subscription must be installed before LoadResult and released on every exit.
type ResultSource interface {
	SubscribeResult(string) (<-chan struct{}, func())
}

type resultWaiters struct {
	signal chan struct{}
	refs   int
}

// SubscribeResult allocates entries only for active waiters. It does not
// retain historical job IDs; callers must always invoke release exactly once.
func (w *Wakeup) SubscribeResult(id string) (<-chan struct{}, func()) {
	if w == nil {
		return nil, func() {}
	}
	w.mu.Lock()
	if w.results == nil {
		w.results = make(map[string]*resultWaiters)
	}
	entry := w.results[id]
	if entry == nil {
		entry = &resultWaiters{signal: make(chan struct{})}
		w.results[id] = entry
	}
	entry.refs++
	w.mu.Unlock()
	var once sync.Once
	return entry.signal, func() {
		once.Do(func() {
			w.mu.Lock()
			defer w.mu.Unlock()
			entry.refs--
			if entry.refs == 0 && w.results[id] == entry {
				delete(w.results, id)
			}
		})
	}
}

// NotifyResult wakes only subscribers for this job. Notify after a confirmed
// durable commit, never inside a transaction that may roll back.
func (w *Wakeup) NotifyResult(id string) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.notifyResultLocked(id)
}

func (w *Wakeup) notifyResultLocked(id string) {
	if entry := w.results[id]; entry != nil {
		close(entry.signal)
		delete(w.results, id)
	}
}

// NotifyApplied broadcasts acknowledged transitions after their commits.
// A failed item never wakes its result waiters. One batch needs only one
// ready broadcast and one lock acquisition. These remain local hints.
func (w *Wakeup) NotifyApplied(items []ApplyItem, errs []error) {
	if w == nil || len(items) != len(errs) || len(items) == 0 {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	ready := false
	for i, err := range errs {
		if err != nil {
			continue
		}
		ready = true
		if items[i].Transition.Complete {
			w.notifyResultLocked(items[i].Job.ID)
		}
	}
	if ready {
		w.notifyReadyLocked()
	}
}
