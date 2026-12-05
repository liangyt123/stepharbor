package gorm

import (
	"context"
	"errors"
	"sort"
	"time"

	"gorm.io/gorm"

	"stepharbor/src/queue"
)

// applyDirect uses a single conditional UPDATE as the fence and row lock.
// It must run in a transaction; the caller inserts the result and invokes
// any application effect before committing. Wait/outbox transitions use the
// existing locked read path because they depend on current inbox metadata.
func applyDirect(tx *gorm.DB, t queue.TableNames, job queue.Job, change queue.Transition) (*resultRow,error) {
	updates:=map[string]any{"state":"ready","lease_until":nil,"attempt":0,"last_error":"","wait_key":"","wait_until":nil}
	if change.Complete {
		updates["state"]="done"
		updates["payload"]=[]byte{}
	} else {
		updates["kind"]=change.Next
		updates["generation"]=gorm.Expr("generation + 1")
		// The claimed payload may be caller-modified; write the authoritative
		// new checkpoint rather than relying on an unverified equality check.
		if !change.KeepPayload { updates["payload"]=change.Payload }
		updates["ready_at"]=time.Now().UTC()
		updates["fence"]=gorm.Expr("fence + 1")
	}
	result:=tx.Table(t.Jobs).Where("id = ? AND state = ? AND fence = ? AND lease_until > ?",job.ID,"running",job.Fence,time.Now().UTC()).Updates(updates)
	if result.Error!=nil{return nil,result.Error}
	if result.RowsAffected!=1{return nil,queue.ErrLeaseLost}
	if change.Complete&&len(change.Result)>0{return &resultRow{JobID:job.ID,Payload:change.Result},nil}
	return nil,nil
}

// ApplyBatch coalesces independent Next/Complete transitions without effects
// or outbox into bounded transactions. Stale fences and invalid inputs fail
// independently. On a database/commit failure all unacknowledged items in the
// affected chunk receive an error; no item is reported successful after rollback.
// Wait, effect and outbox transitions retain the ordinary isolated Apply path.
func(s Store) ApplyBatch(ctx context.Context,items []queue.ApplyItem)[]error{
	errs:=make([]error,len(items))
	if s.DB==nil{
		for i:=range errs{errs[i]=errors.New("queue gorm: database is required")}
		return errs
	}
	t,err:=s.names()
	if err!=nil{for i:=range errs{errs[i]=err};return errs}
	for start:=0;start<len(items);start+=32{
		end:=min(start+32,len(items))
		ids:=make([]int,0,end-start)
		seen:=make(map[string]bool,end-start)
		for i:=start;i<end;i++{
			item:=items[i]
			if item.Job.ID==""||item.Job.Fence==0{errs[i]=errors.New("queue gorm: invalid transition job");continue}
			if err:=item.Transition.Validate();err!=nil{errs[i]=err;continue}
			if s.EnableOutbox||item.Transition.Wait!=nil||(item.Transition.Effect!=nil&&!item.Transition.BatchEffect)||seen[item.Job.ID]{
				// Flush pending work before an ordered same-job or special
				// transition. Do not reorder a later operation before it.
				s.applyChunk(ctx,t,items,ids,errs)
				ids=ids[:0];clear(seen)
				errs[i]=s.Apply(ctx,item.Job,item.Transition)
				continue
			}
			seen[item.Job.ID]=true
			ids=append(ids,i)
		}
		s.applyChunk(ctx,t,items,ids,errs)
	}
	for i,err:=range errs{if err==nil&&items[i].Transition.Complete{s.Wakeup.NotifyResult(items[i].Job.ID)}}
	for _,err:=range errs{if err==nil{s.Wakeup.Notify();break}}
	return errs
}
func(s Store) applyChunk(ctx context.Context,t queue.TableNames,items []queue.ApplyItem,ids []int,errs []error){
	if len(ids)==0{return}
	sort.Slice(ids,func(i,j int)bool{return items[ids[i]].Job.ID<items[ids[j]].Job.ID})
	if len(ids)>1{
		fenceMismatch:=false
		err:=s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
			if err:=applyBulk(tx,t,items,ids);err!=nil{fenceMismatch=errors.Is(err,errBulkFenceMismatch);return err}
			for _,i:=range ids{if effect:=items[i].Transition.Effect;effect!=nil{if err:=effect(tx);err!=nil{return err}}}
			return nil
		})
		if err==nil{return}
		if !fenceMismatch||!errors.Is(err,errBulkFenceMismatch){
			// An infrastructure or commit error may have an unknown outcome.
			// Do not replay it as though the transaction definitely rolled back.
			for _,i:=range ids{errs[i]=err}
			return
		}
		// Only a known pre-commit fence mismatch triggers the slow path.
		// No bulk result was acknowledged, and the callback returned an error.
	}
	s.applyIndividually(ctx,t,items,ids,errs)
}

func(s Store) applyIndividually(ctx context.Context,t queue.TableNames,items []queue.ApplyItem,ids []int,errs []error){
	if len(ids)==0{return}
	// Consistent primary-key lock order among concurrent batchers.
	sort.Slice(ids,func(i,j int)bool{return items[ids[i]].Job.ID<items[ids[j]].Job.ID})
	err:=s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
		results:=make([]resultRow,0,len(ids))
		for _,i:=range ids{
			row,err:=applyDirect(tx,t,items[i].Job,items[i].Transition)
			if errors.Is(err,queue.ErrLeaseLost){errs[i]=err;continue}
			if err!=nil{return err}
			if row!=nil{results=append(results,*row)}
		}
		if len(results)>0{if err:=tx.Table(t.Results).Create(&results).Error;err!=nil{return err}}
		for _,i:=range ids{
			if errs[i]==nil&&items[i].Transition.Effect!=nil{if err:=items[i].Transition.Effect(tx);err!=nil{return err}}
		}
		return nil
	})
	if err!=nil{for _,i:=range ids{if errs[i]==nil{errs[i]=err}}}
}
