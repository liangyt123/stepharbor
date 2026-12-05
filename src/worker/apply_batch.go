package worker

import (
	"context"
	"errors"
	"time"

	"stepharbor/src/queue"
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
	for {
		select {
		case <-ctx.Done(): return
		case first:=<-b.input: calls=append(calls,first)
		}
		timer.Reset(b.delay)
	collect:
		for len(calls)<b.size {
			select {
			case <-ctx.Done(): return
			case <-timer.C: break collect
			case call:=<-b.input: calls=append(calls,call)
			}
		}
		timer.Stop()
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
			results:=b.store.ApplyBatch(batchCtx,items)
			cancel()
			for i,call:=range calls {
				if len(results)!=len(calls) { call.done<-errors.New("worker: invalid batch response") } else { call.done<-results[i] }
			}
		}
		clear(calls);clear(items)
		calls=calls[:0];items=items[:0]
	}
}
