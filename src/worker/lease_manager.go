package worker

import (
	"context"
	"sync"
	"time"

	"stepharbor/src/queue"
	"stepharbor/src/scheduler"
)

// One manager per Run. Only jobs that survive a renewal interval generate
// a renewal RPC. Entries are per lease (not per job ID) so a stale renewal
// cannot cancel a subsequent durable continuation.
type leaseManager struct {
	store queue.Store
	lease,interval time.Duration
	mu sync.Mutex
	active map[*leaseEntry]struct{}
}
type leaseEntry struct {
	ctx context.Context
	cancel context.CancelFunc
	job queue.Job
	due time.Time
	err error
}

func newLeaseManager(store queue.Store, lease time.Duration)*leaseManager{
	return &leaseManager{store:store,lease:lease,interval:lease/3,active:make(map[*leaseEntry]struct{})}
}

func (m *leaseManager) register(ctx context.Context,cancel context.CancelFunc,job queue.Job)func()error{
	now:=time.Now()
	due:=now.Add(m.interval)
	// A claimed job may have waited for CPU capacity before registration.
	// Use the advertised deadline to request an earlier renewal, but let
	// the store decide whether the lease is valid (server clock may differ).
	if !job.LeaseUntil.IsZero(){
		due=minTime(due,job.LeaseUntil.Add(-2*m.interval))
	}
	e:=&leaseEntry{ctx:ctx,cancel:cancel,job:job,due:due}
	m.mu.Lock();m.active[e]=struct{}{};m.mu.Unlock()
	return func()error{
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.active,e)
		return e.err
	}
}

func minTime(a,b time.Time)time.Time{if a.Before(b){return a};return b}

func(m *leaseManager) run(ctx context.Context){
	ticker:=time.NewTicker(m.interval/4)
	defer ticker.Stop()
	for{
		select{
		case <-ctx.Done():return
		case <-ticker.C:m.renewDue(ctx,time.Now())
		}
	}
}

func(m *leaseManager) renewDue(ctx context.Context,now time.Time){
	m.mu.Lock()
	var due []*leaseEntry
	for e:=range m.active{
		if !e.due.After(now)&&e.ctx.Err()==nil{due=append(due,e)}
	}
	m.mu.Unlock()
	// Bound in-flight renewal I/O independently of workflow concurrency.
	// Unlike per-step tickers, short steps allocate no renewal goroutine.
	scheduler.ParallelEach(ctx,due,8,func(_ context.Context,e *leaseEntry){
		m.mu.Lock()
		_,active:=m.active[e]
		m.mu.Unlock()
		if !active||e.ctx.Err()!=nil{return}
		started:=time.Now()
		renewCtx,cancel:=context.WithTimeout(e.ctx,m.interval)
		err:=m.store.Renew(renewCtx,e.job,m.lease)
		cancel()
		m.mu.Lock()
		defer m.mu.Unlock()
		// Completion may have removed this exact lease during the RPC.
		// Do not report or cancel a later lease in that case.
		if _,ok:=m.active[e];!ok{return}
		if err!=nil{
			e.err=err
			delete(m.active,e)
			e.cancel()
			return
		}
		e.due=started.Add(m.interval)
	})
}
