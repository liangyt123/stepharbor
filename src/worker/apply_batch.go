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
			if err:=call.ctx.Err();err!=nil{call.done<-err;continue}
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
			var results []error
			err:=b.resources.Database(batchCtx,func()error{
				results=b.store.ApplyBatch(batchCtx,items)
				return nil
			})
			cancel()
			if err!=nil{results=make([]error,n);for i:=range results{results[i]=err}}
			lastDispatch=time.Now()
			if b.adaptive{policy.observe(n,b.size)}
			for i,call:=range calls {
				if len(results)!=len(calls) { call.done<-errors.New("worker: invalid batch response") } else { call.done<-results[i] }
			}
		}
		clear(calls);clear(items)
		calls=calls[:0];items=items[:0]
	}
}
