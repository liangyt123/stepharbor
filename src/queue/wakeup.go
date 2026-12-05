package queue

import "sync"

// Wakeup is an optional in-process, coalescing broadcast hint. The zero
// value is ready to use. Subscribe before checking the durable queue to
// avoid missing a commit that occurs between the check and the idle wait.
// Hints have no durability or delivery guarantee across processes.
type Wakeup struct{
	mu sync.Mutex
	signal chan struct{}
}

func (w *Wakeup) ReadySignal() <-chan struct{}{
	if w==nil{return nil}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.signal==nil{w.signal=make(chan struct{})}
	return w.signal
}

func (w *Wakeup) Notify(){
	if w==nil{return}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.signal!=nil{close(w.signal);w.signal=nil}
}

// ReadySource exposes an in-process wakeup hint to a worker. A nil channel
// disables hints; polling remains the correctness and deadline fallback.
type ReadySource interface{
	ReadySignal() <-chan struct{}
}
