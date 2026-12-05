package worker

import(
	"context"
	"testing"
	"time"

	"stepharbor/src/queue"
)
type continuationModeStore struct{queue.Store}
func(continuationModeStore)SupportsContinuation()bool{return true}
func(continuationModeStore)Advance(context.Context,queue.Job,queue.Transition,time.Duration)(queue.Job,error){return queue.Job{},nil}
func TestPersistenceModeDefaultsAndOverrides(t *testing.T){
	for _,tc:=range []struct{name string;store queue.Store;mode PersistenceMode;size,want int;fail bool}{
		{"continuation-auto",continuationModeStore{},PersistenceAuto,0,1,false},
		{"non-continuation-auto",&laneStore{},PersistenceAuto,0,8,false},
		{"explicit-batch",continuationModeStore{},PersistenceAuto,4,4,false},
		{"batch-mode",continuationModeStore{},PersistenceBatching,0,8,false},
		{"direct-mode",&laneStore{},PersistenceDirect,0,1,false},
		{"conflict",&laneStore{},PersistenceDirect,4,0,true},
		{"invalid",&laneStore{},"unknown",0,0,true},
	}{t.Run(tc.name,func(t *testing.T){
		w,err:=New(Config{Store:tc.store,Kind:"test",Version:"1",Concurrency:8,PersistenceMode:tc.mode,ApplyBatch:tc.size,Handler:func(context.Context,queue.Job)(queue.Transition,error){return queue.Transition{Complete:true},nil}})
		if tc.fail{if err==nil{t.Fatal("expected validation error")};return}
		if err!=nil||w.cfg.ApplyBatch!=tc.want{t.Fatalf("worker=%+v err=%v want=%d",w,err,tc.want)}
	})}
}
