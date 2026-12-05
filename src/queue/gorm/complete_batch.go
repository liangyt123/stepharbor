package gorm

import (
 "context"
 "errors"
 "sort"

 "gorm.io/gorm"
 "stepharbor/src/queue"
)

// CompleteBatchWithEffect commits a bounded group of distinct terminal jobs
// and one aggregate effect atomically. The effect sees only successfully
// fenced items, in input order. It must never perform external I/O.
// On an unknown transaction/commit outcome, do not retry automatically.
func(s Store) CompleteBatchWithEffect(ctx context.Context,items []queue.ApplyItem,effect func(queue.Transaction,[]queue.ApplyItem)error)[]error{
 out:=make([]error,len(items))
 fail:=func(err error)[]error{for i:=range out{out[i]=err};return out}
 if s.DB==nil||effect==nil||len(items)>32||s.EnableOutbox{return fail(errors.New("queue gorm: invalid aggregate completion"))}
 if len(items)==0{return out}
 t,err:=s.names();if err!=nil{return fail(err)}
 ids:=make([]int,0,len(items))
 seen:=make(map[string]bool,len(items))
 for i,item:=range items{
  if item.Job.ID==""||item.Job.Fence==0||!item.Transition.Complete||item.Transition.Effect!=nil||item.Transition.Spawn!=nil||seen[item.Job.ID]{
   return fail(errors.New("queue gorm: aggregate completion requires distinct plain terminal jobs"))
  }
  if err:=item.Transition.Validate();err!=nil{return fail(err)}
  seen[item.Job.ID]=true;ids=append(ids,i)
 }
 sort.Slice(ids,func(i,j int)bool{return items[ids[i]].Job.ID<items[ids[j]].Job.ID})
 // The optimistic bulk path is safe only while all fences match.
 // The sentinel can arise only before the aggregate callback/commit.
 bulkMismatch:=false
 err=s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
  if err:=applyBulk(tx,t,items,ids);err!=nil{
   bulkMismatch=errors.Is(err,errBulkFenceMismatch)
   return err
  }
  return effect(tx,items)
 })
 if bulkMismatch&&errors.Is(err,errBulkFenceMismatch){
  err=s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
   rows:=make([]resultRow,0,len(ids))
   for _,i:=range ids{
    row,err:=applyDirect(tx,t,items[i].Job,items[i].Transition)
    if errors.Is(err,queue.ErrLeaseLost){out[i]=err;continue}
    if err!=nil{return err}
    if row!=nil{rows=append(rows,*row)}
   }
   if len(rows)>0{if err:=tx.Table(t.Results).Create(&rows).Error;err!=nil{return err}}
   accepted:=make([]queue.ApplyItem,0,len(items))
   for i,item:=range items{if out[i]==nil{accepted=append(accepted,item)}}
   if len(accepted)==0{return nil}
   return effect(tx,accepted)
  })
 }
 if err!=nil{
  for i:=range out{if out[i]==nil{out[i]=err}}
  return out
 }
 notified:=false
 for i,e:=range out{if e==nil{s.Wakeup.NotifyResult(items[i].Job.ID);notified=true}}
 if notified{s.Wakeup.Notify()}
 return out
}
