package orchestration

import (
 "context"
 "errors"
 "strings"

 "gorm.io/gorm"
 "gorm.io/gorm/clause"
 "stepharbor/src/queue"
)

var _ queue.BatchApplier=ChildStore{}

// childGroup is only a grouping hint. The transaction verifies membership
// against the persisted group before acknowledging any terminal result.
func childGroup(id string)string{
 rest,ok:=strings.CutPrefix(id,"child:");if !ok{return ""}
 group,_,ok:=strings.Cut(rest,":");if !ok||!groupIDPattern.MatchString(group){return ""}
 return group
}

// ApplyBatch batches contiguous plain completions of one group. Effects,
// waits, nested spawn, duplicate IDs and outbox retain isolated Apply.
// One group per transaction avoids cross-group lock ordering and preserves
// each job's input ordering. Cap both item count and result payload size.
func(s ChildStore) ApplyBatch(ctx context.Context,items []queue.ApplyItem)[]error{
 out:=make([]error,len(items))
 for start:=0;start<len(items);{
  item:=items[start]
  group:=childGroup(item.Job.ID)
  if s.base.EnableOutbox||group==""||!plainCompletion(item){
   out[start]=s.Apply(ctx,item.Job,item.Transition);start++;continue
  }
  end:=start+1
  size:=len(item.Transition.Result)
  seen:=map[string]bool{item.Job.ID:true}
  for end<len(items)&&end-start<32{
   next:=items[end]
   if !plainCompletion(next)||childGroup(next.Job.ID)!=group||seen[next.Job.ID]||size>1<<20||len(next.Transition.Result)>1<<20-size{break}
   seen[next.Job.ID]=true;size+=len(next.Transition.Result);end++
  }
  if end-start==1{out[start]=s.Apply(ctx,item.Job,item.Transition)}else{
   result:=s.base.CompleteBatchWithEffect(ctx,items[start:end],func(tx queue.Transaction,accepted []queue.ApplyItem)error{
    db,ok:=tx.(*gorm.DB);if !ok{return errors.New("orchestration: invalid batch transaction")}
    return s.join.completeBatch(db,group,accepted)
   })
   copy(out[start:end],result)
  }
  start=end
 }
 return out
}

func plainCompletion(item queue.ApplyItem)bool{
 t:=item.Transition
 return item.Job.Fence!=0&&t.Complete&&t.Effect==nil&&t.Spawn==nil&&t.Validate()==nil
}

func(s *SQL) completeBatch(tx *gorm.DB,gid string,items []queue.ApplyItem)error{
 // Base adapter has already fenced and locked all accepted job rows.
 // Acquire the same group lock as isolated completion and cancellation.
 var group groupRow
 if err:=tx.Table(s.groups).Clauses(clause.Locking{Strength:"UPDATE"}).Where("id = ?",gid).Take(&group).Error;err!=nil{return err}
 if group.Finished+len(items)>group.Expected{return errors.New("orchestration: counter overflow")}
 finished,successes:=group.Finished,group.Successes
 decisionAt,satisfied:=group.DecisionAt,group.Satisfied
 // A batch has one commit instant. Resolve ties by submission order;
 // only the prefix that first meets the policy enters the snapshot.
 for _,item:=range items{
  finished++;successes++
  r:=tx.Table(s.children).Where("group_id = ? AND id = ? AND terminal = ?",gid,item.Job.ID,false).Updates(map[string]any{
   "terminal":true,"failed":false,"cancelled":false,"error":"","payload":item.Transition.Result,"sequence":finished,
  })
  if r.Error!=nil{return r.Error}
  if r.RowsAffected!=1{return errors.New("orchestration: batch receipt membership mismatch")}
  if decisionAt==0{
   ready,ok:=decide(JoinPolicy(group.Policy),group.Quorum,group.Expected,finished,successes)
   if ready{decisionAt,satisfied=finished,ok}
  }
 }
 if err:=tx.Table(s.groups).Where("id = ?",gid).Updates(map[string]any{
  "finished":finished,"successes":successes,"decision_at":decisionAt,"satisfied":satisfied,
 }).Error;err!=nil{return err}
 if group.DecisionAt==0&&decisionAt>0{return s.wake(tx,group)}
 return nil
}
