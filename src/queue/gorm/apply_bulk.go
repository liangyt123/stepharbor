package gorm

import (
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"

	"stepharbor/src/queue"
)

// errBulkFenceMismatch never escapes a successful transaction. A count
// mismatch cannot identify which fence was stale without RETURNING. Roll
// back the speculative transaction, then use individually fenced updates.
var errBulkFenceMismatch = errors.New("queue gorm: bulk transition fence mismatch")

const bulkPayloadBudget = 1 << 20

func transitionShape(t queue.Transition) int {
	if t.Complete { return 0 }
	if t.KeepPayload { return 1 }
	return 2
}

// applyBulk groups adjacent, primary-key-ordered transitions by update
// shape, preserving consistent lock acquisition order as much as possible.
// CASE and ordinary conditional UPDATE work across the supported SQL dialects.
// Bound variable payload size to avoid enormous SQL statements.
func applyBulk(tx *gorm.DB,t queue.TableNames,items []queue.ApplyItem,ids []int)error{
	results:=make([]resultRow,0,len(ids))
	for start:=0;start<len(ids);{
		shape:=transitionShape(items[ids[start]].Transition)
		end:=start+1
		size:=len(items[ids[start]].Transition.Payload)
		for end<len(ids)&&transitionShape(items[ids[end]].Transition)==shape{
			n:=len(items[ids[end]].Transition.Payload)
			if shape==2 && (size>bulkPayloadBudget || n>bulkPayloadBudget-size){break}
			size+=n
			end++
		}
		if end-start==1{
			item:=items[ids[start]]
			row,err:=applyDirect(tx,t,item.Job,item.Transition)
			if errors.Is(err,queue.ErrLeaseLost){return errBulkFenceMismatch}
			if err!=nil{return err}
			if row!=nil{results=append(results,*row)}
		}else{
			if err:=applyBulkGroup(tx,t,items,ids[start:end],shape);err!=nil{return err}
			if shape==0{
				for _,i:=range ids[start:end]{
					item:=items[i]
					if len(item.Transition.Result)>0{results=append(results,resultRow{JobID:item.Job.ID,Payload:item.Transition.Result})}
				}
			}
		}
		start=end
	}
	if len(results)>0{return tx.Table(t.Results).Create(&results).Error}
	return nil
}

func applyBulkGroup(tx *gorm.DB,t queue.TableNames,items []queue.ApplyItem,ids []int,shape int)error{
	now:=time.Now().UTC()
	updates:=map[string]any{
		"state":"ready","lease_until":nil,"attempt":0,"last_error":"",
		"wait_key":"","wait_until":nil,
	}
	if shape==0{
		updates["state"]="done"
		updates["payload"]=[]byte{}
	}else{
		updates["generation"]=gorm.Expr("generation + 1")
		updates["fence"]=gorm.Expr("fence + 1")
		updates["ready_at"]=now
		updates["kind"]=caseByID(items,ids,"kind",func(item queue.ApplyItem)any{return item.Transition.Next})
		if shape==2{
			updates["payload"]=caseByID(items,ids,"payload",func(item queue.ApplyItem)any{return item.Transition.Payload})
		}
	}
	predicates:=make([]string,0,len(ids))
	args:=make([]any,0,2*len(ids))
	for _,i:=range ids{
		predicates=append(predicates,"(id = ? AND fence = ?)")
		args=append(args,items[i].Job.ID,items[i].Job.Fence)
	}
	r:=tx.Table(t.Jobs).Where("state = ? AND lease_until > ?","running",now).
		Where("("+strings.Join(predicates," OR ")+")",args...).Updates(updates)
	if r.Error!=nil{return r.Error}
	if r.RowsAffected!=int64(len(ids)){return errBulkFenceMismatch}
	return nil
}

// column is an internal fixed schema identifier (kind or payload), never
// user input. ELSE column preserves the column's SQL type for binary data.
func caseByID(items []queue.ApplyItem,ids []int,column string,value func(queue.ApplyItem)any)any{
	var sql strings.Builder
	sql.WriteString("CASE id")
	args:=make([]any,0,len(ids)*2)
	for _,i:=range ids{
		item:=items[i]
		sql.WriteString(" WHEN ? THEN ?")
		args=append(args,item.Job.ID,value(item))
	}
	sql.WriteString(" ELSE "+column+" END")
	return gorm.Expr(sql.String(),args...)
}
