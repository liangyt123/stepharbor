package worker

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"stepharbor/src/queue"
)

type recordingBatch struct {
	mu sync.Mutex
	sizes []int
}
func (s *recordingBatch) ApplyBatch(_ context.Context, items []queue.ApplyItem) []error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sizes=append(s.sizes,len(items))
	out:=make([]error,len(items))
	for i,item:=range items{if item.Job.ID=="bad"{out[i]=queue.ErrLeaseLost}}
	return out
}
func TestApplyBatcherCoalescesAndIsolatesErrors(t *testing.T){
	ctx,cancel:=context.WithCancel(context.Background())
	store:=&recordingBatch{}
	b:=newApplyBatcher(store,3,time.Second,3)
	done:=make(chan struct{})
	go func(){defer close(done);b.run(ctx)}()
	defer func(){cancel();<-done}()
	var wg sync.WaitGroup
	for _,id:=range []string{"a","bad","c"}{
		wg.Add(1)
		go func(id string){
			defer wg.Done()
			err:=b.submit(ctx,queue.ApplyItem{Job:queue.Job{ID:id}})
			if id=="bad"{if !errors.Is(err,queue.ErrLeaseLost){t.Errorf("bad=%v",err)}}else if err!=nil{t.Errorf("%s=%v",id,err)}
		}(id)
	}
	wg.Wait()
	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.sizes)!=1||store.sizes[0]!=3{t.Fatalf("batch sizes %v",store.sizes)}
}

func TestApplyBatcherSkipsCancelledBeforeDispatch(t *testing.T){
	ctx,cancel:=context.WithCancel(context.Background())
	store:=&recordingBatch{}
	b:=newApplyBatcher(store,2,time.Second,2)
	expired,stop:=context.WithCancel(ctx)
	stop()
	a:=applyCall{ctx:expired,item:queue.ApplyItem{Job:queue.Job{ID:"cancelled"}},done:make(chan error,1)}
	valid:=applyCall{ctx:ctx,item:queue.ApplyItem{Job:queue.Job{ID:"valid"}},done:make(chan error,1)}
	b.input<-a;b.input<-valid
	done:=make(chan struct{})
	go func(){defer close(done);b.run(ctx)}()
	defer func(){cancel();<-done}()
	select{
	case err:=<-a.done:if !errors.Is(err,context.Canceled){t.Fatal(err)}
	case <-time.After(2*time.Second):t.Fatal("cancelled item did not finish")
	}
	select{
	case err:=<-valid.done:if err!=nil{t.Fatal(err)}
	case <-time.After(2*time.Second):t.Fatal("valid item did not finish")
	}
	store.mu.Lock();defer store.mu.Unlock()
	if len(store.sizes)!=1||store.sizes[0]!=1{t.Fatalf("unexpected batch sizes %v",store.sizes)}
}
