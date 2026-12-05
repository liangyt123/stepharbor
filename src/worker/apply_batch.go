package worker

import (
	"context"
	"errors"
	"time"

	"stepharbor/src/queue"
)

type applyCall struct {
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
	// Only job identity and fence are needed by the batch contract, but
	// adapters may inspect the full Job. Keep caller-owned inputs immutable.
	call:=applyCall{item:item,done:make(chan error,1)}
	select {
	case <-ctx.Done(): return ctx.Err()
	case b.input<-call:
	}
	select {
	case <-ctx.Done(): return ctx.Err()
	case err:=<-call.done: return err
	}
}

func (b *applyBatcher) run(ctx context.Context) {
	calls:=make([]applyCall,0,b.size)
	items:=make([]queue.ApplyItem,0,b.size)
	for {
		select {
		case <-ctx.Done(): return
		case first:=<-b.input: calls=append(calls,first)
		}
		timer:=time.NewTimer(b.delay)
	collect:
		for len(calls)<b.size {
			select {
			case <-ctx.Done(): timer.Stop();return
			case <-timer.C: break collect
			case call:=<-b.input: calls=append(calls,call)
			}
		}
		timer.Stop()
		for _,call:=range calls { items=append(items,call.item) }
		results:=b.store.ApplyBatch(ctx,items)
		for i,call:=range calls {
			if len(results)!=len(calls) { call.done<-errors.New("worker: invalid batch response") } else { call.done<-results[i] }
		}
		clear(calls);clear(items)
		calls=calls[:0];items=items[:0]
	}
}
