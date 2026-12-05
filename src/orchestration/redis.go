package orchestration

import (
 "context"
 "errors"
 "time"

 "stepharbor/src/queue"
 redisqueue "stepharbor/src/queue/redis"
)

// Redis is opt-in. Parent workers use the base Store; spawned children use
// ChildStore, which exposes only join-aware terminal batch persistence.
type Redis struct{Base redisqueue.Store}
func(g Group) Spawn(children []queue.Job)*queue.Spawn{return &queue.Spawn{GroupID:g.ID,Children:children,Policy:g.Policy,Quorum:g.Quorum}}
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


var _ DecisionReader=Redis{}
func(s Redis) Decision(ctx context.Context,g Group)(Decision,error){
	satisfied,rows,err:=s.Base.JoinDecision(ctx,g.ParentID,g.ID)
	if errors.Is(err,queue.ErrEventPending){return Decision{},ErrPending}
	if err!=nil{return Decision{},err}
	out:=Decision{Satisfied:satisfied,Receipts:make([]ChildResult,len(rows))}
	for i,row:=range rows{out.Receipts[i]=ChildResult(row)}
	return out,nil
}

// ApplyBatch never forwards terminal items to the ordinary queue batch path.
func(s RedisChildStore) ApplyBatch(ctx context.Context,items []queue.ApplyItem)[]error{return s.base.ApplyChildBatch(ctx,items)}
var _ queue.BatchApplier=RedisChildStore{}


var _ RetentionStore=Redis{}
func(s Redis) ReleaseGroup(ctx context.Context,g Group)(bool,error){
 released,err:=s.Base.ReleaseJoinGroup(ctx,g.ParentID,g.ID)
 if errors.Is(err,redisqueue.ErrJoinBusy){return false,ErrGroupBusy}
 return released,err
}

// RenewBatch only renews lease fences; terminal writes remain join-aware.
func(s RedisChildStore) RenewBatch(ctx context.Context,jobs []queue.Job,lease time.Duration)[]error{return s.base.RenewBatch(ctx,jobs,lease)}
var _ queue.BatchRenewer=RedisChildStore{}
