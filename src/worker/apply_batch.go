package worker

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"stepharbor/src/queue"
	"stepharbor/src/scheduler"
)

type applyCall struct {
	ctx context.Context
	item queue.ApplyItem
	done chan error
	lease time.Duration
	advanced chan queue.AdvanceResult
	queuedAt time.Time
}

type applyBatcher struct {
	store queue.BatchApplier
	size int
	delay time.Duration
	input chan applyCall
	resources *scheduler.Resources
	adaptive bool
	observe func(PersistenceBatch)
	shards []*applyBatcher
	pending atomic.Int64
	controller *persistenceController
}

func newApplyBatcher(store queue.BatchApplier, size int, delay time.Duration, capacity int) *applyBatcher {
	return &applyBatcher{store:store,size:size,delay:delay,input:make(chan applyCall,capacity)}
}

// Stable routing keeps one job on the same dispatcher even with multiple
// lanes. Only the root owns the shard list and adaptive pending counter.
func(b *applyBatcher) lane(id string)*applyBatcher{
	if len(b.shards)<=1{return b}
	var h uint32=2166136261
	for i:=0;i<len(id);i++{h=(h^uint32(id[i]))*16777619}
	return b.shards[int(h%uint32(len(b.shards)))]
}

func (b *applyBatcher) submit(ctx context.Context, item queue.ApplyItem) error {
	b=b.lane(item.Job.ID)
	call:=applyCall{ctx:ctx,item:item,done:make(chan error,1)}
	if b.observe!=nil{call.queuedAt=time.Now()}
	select {
	case <-ctx.Done(): return ctx.Err()
	case b.input<-call:
	}
	select {
	case err:=<-call.done: return err
	case <-ctx.Done():
		// Prefer a result already acknowledged by the store. A cancellation
		// after dispatch can still leave the remote commit outcome unknown.
		select{case err:=<-call.done:return err;default:return ctx.Err()}
	}
}

func(c applyCall) finish(result queue.AdvanceResult){
	if c.advanced!=nil{c.advanced<-result}else{c.done<-result.Err}
}
func(b *applyBatcher) submitAdvance(ctx context.Context,item queue.ApplyItem,lease time.Duration)(queue.Job,error){
	b=b.lane(item.Job.ID)
	call:=applyCall{ctx:ctx,item:item,lease:lease,advanced:make(chan queue.AdvanceResult,1)}
	if b.observe!=nil{call.queuedAt=time.Now()}
	select{case <-ctx.Done():return queue.Job{},ctx.Err();case b.input<-call:}
	select{
	case result:=<-call.advanced:return result.Job,result.Err
	case <-ctx.Done():
		select{case result:=<-call.advanced:return result.Job,result.Err;default:return queue.Job{},ctx.Err()}
	}
}

func (b *applyBatcher) run(ctx context.Context) {
	calls:=make([]applyCall,0,b.size)
	items:=make([]queue.ApplyItem,0,b.size)
	ordered:=make([]applyCall,0,b.size)
	timer:=time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	policy:=newBatchDelay(b.delay)
	var lastDispatch time.Time
	for {
		select {
		case <-ctx.Done(): return
		case first:=<-b.input: calls=append(calls,first)
		}
		// Drain already queued submissions without paying a timer delay.
	drain:
		for len(calls)<b.size{
			select{case call:=<-b.input:calls=append(calls,call);default:break drain}
		}
		wait:=b.delay
		if b.adaptive{wait=policy.wait(time.Since(lastDispatch),len(calls))}
		if len(calls)<b.size&&wait>0{
			timer.Reset(wait)
	collect:
		for len(calls)<b.size {
			select {
			case <-ctx.Done(): return
			case <-timer.C: break collect
			case call:=<-b.input: calls=append(calls,call)
			}
		}
		timer.Stop()
		}
		// Drop cancelled submissions before dispatch. Respect the earliest
		// deadline in the remaining batch instead of using an unbounded
		// Worker lifetime context for a shared database transaction.
		n:=0
		var deadline time.Time
		for _,call:=range calls {
			if err:=call.ctx.Err();err!=nil{call.finish(queue.AdvanceResult{Err:err});continue}
			if d,ok:=call.ctx.Deadline();ok&&(deadline.IsZero()||d.Before(deadline)){deadline=d}
			calls[n]=call;n++
		}
		clear(calls[n:])
		calls=calls[:n]
		if n>0{
			ordered=groupPersistenceCalls(ordered[:0],calls)
			for _,call:=range ordered{items=append(items,call.item)}
			batchCtx:=ctx
			cancel:=func(){}
			if !deadline.IsZero(){batchCtx,cancel=context.WithDeadline(ctx,deadline)}
			// Independent calls are grouped by operation. Duplicate job IDs,
			// waits and non-opt-in effects are conservative order barriers.
			err:=b.resources.Database(batchCtx,func()error{
				for start:=0;start<n;{
					end:=start+1
					for end<n&&ordered[end].lease==ordered[start].lease{end++}
					started:=time.Now()
					if ordered[start].lease>0{
						store,ok:=b.store.(queue.BatchAdvancer)
						if !ok{for _,call:=range ordered[start:end]{call.finish(queue.AdvanceResult{Err:errors.New("worker: batch advance unsupported")})}}else{
							results:=store.AdvanceBatch(batchCtx,items[start:end],ordered[start].lease)
							for i,call:=range ordered[start:end]{
								if len(results)!=end-start{call.finish(queue.AdvanceResult{Err:errors.New("worker: invalid advance batch response")})}else{call.finish(results[i])}
							}
						}
					}else{
						results:=b.store.ApplyBatch(batchCtx,items[start:end])
						for i,call:=range ordered[start:end]{
							if len(results)!=end-start{call.finish(queue.AdvanceResult{Err:errors.New("worker: invalid batch response")})}else{call.finish(queue.AdvanceResult{Err:results[i]})}
						}
					}
					if b.observe!=nil{
						var wait time.Duration
						for _,call:=range ordered[start:end]{if !call.queuedAt.IsZero(){wait+=started.Sub(call.queuedAt)}}
						b.observe(PersistenceBatch{Advance:ordered[start].lease>0,Size:end-start,Capacity:b.size,Duration:time.Since(started),QueueWait:wait/time.Duration(end-start)})
					}
					start=end
				}
				return nil
			})
			cancel()
			if err!=nil{for _,call:=range calls{call.finish(queue.AdvanceResult{Err:err})}}
			lastDispatch=time.Now()
			if b.adaptive{policy.observe(n,b.size)}
		}
		clear(calls);clear(items);clear(ordered)
		calls=calls[:0];items=items[:0]
	}
}
