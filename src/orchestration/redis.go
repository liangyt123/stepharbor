package orchestration

import (
 "context"
 "errors"
 "time"

 "stepharbor/src/queue"
 redisqueue "stepharbor/src/queue/redis"
)

// Redis is opt-in. Parent workers use the base Store; spawned children use
// ChildStore, which cannot accidentally inherit the ordinary BatchApplier.
type Redis struct{Base redisqueue.Store}
func(g Group) Spawn(children []queue.Job)*queue.Spawn{return &queue.Spawn{GroupID:g.ID,Children:children}}
func(s Redis) Results(ctx context.Context,g Group)([]ChildResult,error){
 rows,err:=s.Base.JoinReceipts(ctx,g.ParentID,g.ID)
 if errors.Is(err,queue.ErrEventPending){return nil,ErrPending}
 if err!=nil{return nil,err}
 out:=make([]ChildResult,len(rows))
 for i,row:=range rows{out[i]=ChildResult(row)}
 return out,nil
}

type RedisChildStore struct{queue.Store;base redisqueue.Store}
func(s Redis) ChildStore()RedisChildStore{return RedisChildStore{Store:s.Base,base:s.Base}}
func(s RedisChildStore) Apply(ctx context.Context,j queue.Job,t queue.Transition)error{return s.base.ApplyChild(ctx,j,t)}
func(s RedisChildStore) Fail(ctx context.Context,j queue.Job,err error)error{return s.base.FailChild(ctx,j,err)}
func(s RedisChildStore) ReplayFailed(context.Context,string,string,string,time.Time)error{return errors.New("orchestration: terminal child replay requires a new group")}
var _ queue.Store=RedisChildStore{}


var _ ScopeStore=Redis{}
func(s Redis) Cancel(ctx context.Context,g Group,reason string)(int,error){return s.Base.CancelGroup(ctx,g.ParentID,g.ID,reason)}
