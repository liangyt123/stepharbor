package worker

import (
	"context"
	"errors"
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
}

type applyBatcher struct {
	store queue.BatchApplier
	size int
	delay time.Duration
	input chan applyCall
	resources *scheduler.Resources
	adaptive bool
}

func newApplyBatcher(store queue.BatchApplier, size int, delay time.Duration, capacity int) *applyBatcher {
	return &applyBatcher{store:store,size:size,delay:delay,input:make(chan applyCall,capacity)}
}

func (b *applyBatcher) submit(ctx context.Context, item queue.ApplyItem) error {
	call:=applyCall{ctx:ctx,item:item,done:make(chan error,1)}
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
	call:=applyCall{ctx:ctx,item:item,lease:lease,advanced:make(chan queue.AdvanceResult,1)}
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
			items=append(items,call.item)
		}
		clear(calls[n:])
		calls=calls[:n]
		if n>0{
			batchCtx:=ctx
			cancel:=func(){}
			if !deadline.IsZero(){batchCtx,cancel=context.WithDeadline(ctx,deadline)}
			// Adjacent operations share a dispatch. Different operations or
			// lease durations remain ordered; only actual storage calls hold
			// the database permit.
			err:=b.resources.Database(batchCtx,func()error{
				for start:=0;start<n;{
					end:=start+1
					for end<n&&calls[end].lease==calls[start].lease{end++}
					if calls[start].lease>0{
						store,ok:=b.store.(queue.BatchAdvancer)
						if !ok{for _,call:=range calls[start:end]{call.finish(queue.AdvanceResult{Err:errors.New("worker: batch advance unsupported")})}}else{
							results:=store.AdvanceBatch(batchCtx,items[start:end],calls[start].lease)
							for i,call:=range calls[start:end]{
								if len(results)!=end-start{call.finish(queue.AdvanceResult{Err:errors.New("worker: invalid advance batch response")})}else{call.finish(results[i])}
							}
						}
					}else{
						results:=b.store.ApplyBatch(batchCtx,items[start:end])
						for i,call:=range calls[start:end]{
							if len(results)!=end-start{call.finish(queue.AdvanceResult{Err:errors.New("worker: invalid batch response")})}else{call.finish(queue.AdvanceResult{Err:results[i]})}
						}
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
		clear(calls);clear(items)
		calls=calls[:0];items=items[:0]
	}
}
