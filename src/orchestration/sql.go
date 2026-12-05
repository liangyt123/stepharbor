package orchestration

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"stepharbor/src/queue"
	gormqueue "stepharbor/src/queue/gorm"
)

type SQL struct {
	base gormqueue.Store
	groups string
	children string
	results string
	jobs string
}

type groupRow struct {
	ID string `gorm:"primaryKey;size:64"`
	ParentID string `gorm:"size:128;not null"`
	Deadline time.Time `gorm:"not null"`
	Expected int `gorm:"not null"`
	Finished int `gorm:"not null"`
	Policy int `gorm:"not null;default:0"`
	Quorum int `gorm:"not null;default:0"`
	Successes int `gorm:"not null;default:0"`
	DecisionAt int `gorm:"not null;default:0"`
	Satisfied bool `gorm:"not null;default:false"`
}

type childRow struct {
	ID string `gorm:"primaryKey;size:128"`
	GroupID string `gorm:"size:64;index;not null"`
	Position int `gorm:"not null"`
	Sequence int `gorm:"not null;default:0"`
	Terminal bool `gorm:"not null"`
	Failed bool `gorm:"not null"`
	Cancelled bool `gorm:"not null;default:false"`
	Error string `gorm:"type:text"`
	Payload []byte // legacy prototype receipts; new completions never populate this
	ResultSize int `gorm:"not null;default:0"`
}

var safePrefix=regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]{0,39}$")
var groupIDPattern=regexp.MustCompile("^[a-f0-9]{64}$")
var _ Store = (*SQL)(nil)

func NewSQL(base gormqueue.Store, prefix string) (*SQL,error) {
	if base.DB==nil || !safePrefix.MatchString(prefix) { return nil,errors.New("orchestration: invalid SQL store or prefix") }
	groups,children:=prefix+"_groups",prefix+"_children"
	// Resolve the same defaults as the base adapter, and validate all names
	// before constructing any query.
	names:=base.Tables
	if names.Jobs==""{names.Jobs="workflow_jobs"}
	stem:=strings.TrimSuffix(names.Jobs,"_jobs")
	if names.Events==""{names.Events=stem+"_events"}
	if names.Results==""{names.Results=stem+"_results"}
	if names.Outbox==""{names.Outbox=stem+"_outbox"}
	if _,err:=base.WithTables(names);err!=nil{return nil,err}
	for _,name:=range []string{names.Jobs,names.Events,names.Results,names.Outbox}{
		if name==groups||name==children{return nil,errors.New("orchestration: table collision")}
	}
	return &SQL{base:base,groups:groups,children:children,results:names.Results,jobs:names.Jobs},nil
}

func(s *SQL) EnsureTables(ctx context.Context)error{
	if err:=s.base.EnsureTables(ctx);err!=nil{return err}
	db:=s.base.DB.WithContext(ctx)
	if err:=db.Table(s.groups).AutoMigrate(&groupRow{});err!=nil{return err}
	return db.Table(s.children).AutoMigrate(&childRow{})
}

// Spawn is called ONLY from the parent's fenced Wait transition effect.
// Group, membership, parent checkpoint and children commit or roll back
// together. Duplicate attempts cannot create duplicate groups or children.
func(s *SQL) Spawn(transaction queue.Transaction,g Group,jobs []queue.Job)error{
	tx,ok:=transaction.(*gorm.DB)
	if !ok||tx==nil||!groupIDPattern.MatchString(g.ID)||g.ParentID==""||len(g.ParentID)>128||g.Deadline.IsZero()||len(jobs)<1||len(jobs)>MaxChildren{
		return errors.New("orchestration: invalid spawn")
	}
	for i,j:=range jobs{if j.ID!=g.ChildID(i)||j.ID==g.ParentID{return errors.New("orchestration: invalid child identity")}}
	threshold,err:=queue.JoinThreshold(g.Policy,g.Quorum,len(jobs));if err!=nil{return err}
	if err:=tx.Table(s.groups).Create(&groupRow{ID:g.ID,ParentID:g.ParentID,Deadline:g.Deadline,Expected:len(jobs),Policy:int(g.Policy),Quorum:threshold}).Error;err!=nil{return err}
	members:=make([]childRow,len(jobs))
	for i,j:=range jobs{members[i]=childRow{ID:j.ID,GroupID:g.ID,Position:i}}
	if err:=tx.Table(s.children).CreateInBatches(&members,100).Error;err!=nil{return err}
	return s.base.EnqueueBatch(tx.Statement.Context,tx,jobs)
}

// Results does not consume a worker while children execute. Call it when
// the parent receives the join event. Terminal rows are immutable.
func(s *SQL) Results(ctx context.Context,g Group)([]ChildResult,error){
	db:=s.base.DB.WithContext(ctx)
	var group groupRow
	if err:=db.Table(s.groups).Where("id = ? AND parent_id = ?",g.ID,g.ParentID).Take(&group).Error;err!=nil{return nil,err}
	if group.Finished!=group.Expected{return nil,ErrPending}
	var rows []childRow
	if err:=db.Table(s.children).Where("group_id = ?",g.ID).Order("position").Find(&rows).Error;err!=nil{return nil,err}
	if len(rows)!=group.Expected{return nil,errors.New("orchestration: inconsistent membership")}
	for i,row:=range rows{
		if !row.Terminal||row.Position!=i{return nil,errors.New("orchestration: inconsistent terminal state")}
	}
	return s.hydrate(db,rows)
}

func(s *SQL) terminal(tx *gorm.DB,id string,failed,cancelled bool,reason string,payload []byte)error{
	var child childRow
	if err:=tx.Table(s.children).Select("group_id").Where("id = ?",id).Take(&child).Error;err!=nil{return err}
	var group groupRow
	if err:=tx.Table(s.groups).Clauses(clause.Locking{Strength:"UPDATE"}).Where("id = ?",child.GroupID).Take(&group).Error;err!=nil{return err}
	// Group lock serializes terminal counters across independent children.
	res:=tx.Table(s.children).Where("id = ? AND terminal = ?",id,false).Updates(map[string]any{"terminal":true,"failed":failed,"cancelled":cancelled,"error":reason,"payload":nil,"result_size":len(payload),"sequence":group.Finished+1})
	if res.Error!=nil{return res.Error}
	if res.RowsAffected==0{return nil}
	if group.Finished>=group.Expected{return errors.New("orchestration: counter overflow")}
	finished:=group.Finished+1
	successes:=group.Successes
	if !failed&&!cancelled{successes++}
	ready,satisfied:=decide(JoinPolicy(group.Policy),group.Quorum,group.Expected,finished,successes)
	updates:=map[string]any{"finished":finished,"successes":successes}
	newDecision:=ready&&group.DecisionAt==0
	if newDecision{updates["decision_at"]=finished;updates["satisfied"]=satisfied}
	if err:=tx.Table(s.groups).Where("id = ?",group.ID).Updates(updates).Error;err!=nil{return err}
	if !newDecision{return nil}
	return s.wake(tx,group)
}

func(s *SQL) wake(tx *gorm.DB,group groupRow)error{
	// EmitEvent locks the parent row and wakes its existing durable Wait.
	// A late completion still records the child result; it must not resurrect
	// a timed-out/terminal parent, nor roll back the child.
	if !time.Now().Before(group.Deadline){return nil}
	payloadEvent:=[]byte("join-ready")
	if group.Policy==int(WaitAll){payloadEvent=[]byte("all-terminal")}
	err:=s.base.EmitEvent(tx.Statement.Context,tx,group.ParentID,"join:"+group.ID,payloadEvent)
	if errors.Is(err,gormqueue.ErrEventLate)||errors.Is(err,gormqueue.ErrEventClosed){return nil}
	return err
}

// ChildStore is intentionally opt-in and must only serve spawned child jobs.
// Ordinary workers continue using the original queue store without any new
// queries or tables. The child terminal receipt shares its fenced transaction.
type ChildStore struct {
	queue.Store
	base gormqueue.Store
	join *SQL
}
func(s *SQL) ChildStore() ChildStore{return ChildStore{Store:s.base,base:s.base,join:s}}
var _ queue.Store = ChildStore{}

func(s ChildStore) Apply(ctx context.Context,job queue.Job,change queue.Transition)error{
	if !change.Complete{return s.Store.Apply(ctx,job,change)}
	prior:=change.Effect
	change.Effect=func(tx queue.Transaction)error{
		if prior!=nil{if err:=prior(tx);err!=nil{return err}}
		db,ok:=tx.(*gorm.DB);if !ok{return errors.New("orchestration: invalid child transaction")}
		return s.join.terminal(db,job.ID,false,false,"",change.Result)
	}
	return s.Store.Apply(ctx,job,change)
}
func(s ChildStore) Fail(ctx context.Context,job queue.Job,cause error)error{
	if cause==nil{return errors.New("orchestration: failure cause required")}
	reason:=cause.Error()
	if len(reason)>2048{reason=reason[:2048]}
	return s.base.FailWithEffect(ctx,job,cause,func(tx queue.Transaction)error{
		db,ok:=tx.(*gorm.DB);if !ok{return errors.New("orchestration: invalid child transaction")}
		return s.join.terminal(db,job.ID,true,false,reason,nil)
	})
}
// Terminal children are immutable in WaitAll. To retry a completed group,
// spawn a new logical group instead of replaying one of its terminal members.
func(s ChildStore) ReplayFailed(context.Context,string,string,string,time.Time)error{
	return fmt.Errorf("orchestration: terminal child replay requires a new group")
}


var _ ScopeStore=(*SQL)(nil)

// Cancel revokes all unfinished direct children in one SQL transaction.
// Completion that commits first wins; stale leases cannot persist afterward.
func(s *SQL) Cancel(ctx context.Context,g Group,reason string)(int,error){
    if !groupIDPattern.MatchString(g.ID)||g.ParentID==""||reason==""||len(reason)>2048{return 0,errors.New("orchestration: invalid cancellation")}
    count:=0
    err:=s.base.Transact(ctx,func(transaction queue.Transaction)error{
        tx,ok:=transaction.(*gorm.DB);if !ok{return errors.New("orchestration: invalid transaction")}
        var group groupRow
        if err:=tx.Table(s.groups).Where("id = ? AND parent_id = ?",g.ID,g.ParentID).Take(&group).Error;err!=nil{return err}
        if group.Expected<1||group.Expected>MaxChildren{return errors.New("orchestration: invalid membership count")}
        ids:=make([]string,group.Expected)
        for i:=range ids{ids[i]=g.ChildID(i)}
        cancelled,err:=s.base.CancelJobsInTransaction(tx,ids,reason);if err!=nil{return err}
        // Current read: MySQL repeatable-read must not inspect a stale
        // snapshot after waiting for concurrent terminal transactions.
        if err:=tx.Table(s.groups).Clauses(clause.Locking{Strength:"UPDATE"}).Where("id = ?",g.ID).Take(&group).Error;err!=nil{return err}
        if group.Finished+len(cancelled)!=group.Expected{return errors.New("orchestration: child terminal receipt missing")}
        if len(cancelled)==0{return nil}
        // All member job rows are already locked. Serialize with terminal
        // commits by holding the group lock, then allocate deterministic
        // sequence numbers in spawn order. Each bounded CASE update
        // records many receipts without rereading the group.
        pending:=make(map[string]bool,len(cancelled))
        for _,id:=range cancelled{pending[id]=true}
        // Match Redis: cancellation is ordered by original spawn index.
        cancelled=cancelled[:0]
        for _,id:=range ids{if pending[id]{cancelled=append(cancelled,id)}}
        finished:=group.Finished
        decisionAt,satisfied:=group.DecisionAt,group.Satisfied
        for start:=0;start<len(cancelled);start+=100{
            end:=min(start+100,len(cancelled))
            var expr strings.Builder
            expr.WriteString("CASE id")
            args:=make([]any,0,2*(end-start))
            for _,id:=range cancelled[start:end]{
                finished++
                expr.WriteString(" WHEN ? THEN ?")
                args=append(args,id,finished)
                if decisionAt==0{
                    ready,ok:=decide(JoinPolicy(group.Policy),group.Quorum,group.Expected,finished,group.Successes)
                    if ready{decisionAt,satisfied=finished,ok}
                }
            }
            expr.WriteString(" ELSE sequence END")
            result:=tx.Table(s.children).Where("group_id = ? AND terminal = ? AND id IN ?",group.ID,false,cancelled[start:end]).Updates(map[string]any{
                "terminal":true,"failed":true,"cancelled":true,"error":reason,"payload":[]byte{},"sequence":gorm.Expr(expr.String(),args...),
            })
            if result.Error!=nil{return result.Error}
            if result.RowsAffected!=int64(end-start){return errors.New("orchestration: cancellation receipt mismatch")}
        }
        updates:=map[string]any{"finished":finished,"decision_at":decisionAt,"satisfied":satisfied}
        if err:=tx.Table(s.groups).Where("id = ?",group.ID).Updates(updates).Error;err!=nil{return err}
        if group.DecisionAt==0&&decisionAt>0{if err:=s.wake(tx,group);err!=nil{return err}}
        count=len(cancelled)
        return nil
    })
    if err!=nil{return 0,err};return count,nil
}


var _ DecisionReader=(*SQL)(nil)
func(s *SQL) Decision(ctx context.Context,g Group)(Decision,error){
	db:=s.base.DB.WithContext(ctx)
	var group groupRow
	if err:=db.Table(s.groups).Where("id = ? AND parent_id = ?",g.ID,g.ParentID).Take(&group).Error;err!=nil{return Decision{},err}
	if group.DecisionAt==0{return Decision{},ErrPending}
	var rows []childRow
	if err:=db.Table(s.children).Where("group_id = ? AND terminal = ? AND sequence > ? AND sequence <= ?",g.ID,true,0,group.DecisionAt).Order("position").Find(&rows).Error;err!=nil{return Decision{},err}
	if len(rows)!=group.DecisionAt{return Decision{},errors.New("orchestration: inconsistent decision snapshot")}
	receipts,err:=s.hydrate(db,rows)
	if err!=nil{return Decision{},err}
	return Decision{Satisfied:group.Satisfied,Receipts:receipts},nil
}

// RenewBatch only renews fences; it does not commit terminal transitions.
func(s ChildStore) RenewBatch(ctx context.Context,jobs []queue.Job,lease time.Duration)[]error{return s.base.RenewBatch(ctx,jobs,lease)}
var _ queue.BatchRenewer=ChildStore{}


// hydrate reads canonical results in bounded batches, not one query per
// child. The result length distinguishes legitimate empty results from
// missing/corrupt retained data. Old prototype receipts remain readable.
type storedResult struct{JobID string;Payload []byte}
func(s *SQL) hydrate(db *gorm.DB,rows []childRow)([]ChildResult,error){
	out:=make([]ChildResult,len(rows))
	ids:=make([]string,0,len(rows))
	positions:=make(map[string]int,len(rows))
	for i,row:=range rows{
		out[i]=ChildResult{ID:row.ID,Index:row.Position,Failed:row.Failed,Cancelled:row.Cancelled,Error:row.Error,Payload:row.Payload}
		if row.ResultSize>0{
			if row.Failed||row.Cancelled{return nil,errors.New("orchestration: inconsistent result metadata")}
			ids=append(ids,row.ID);positions[row.ID]=i
		}
	}
	for start:=0;start<len(ids);start+=200{
		end:=min(start+200,len(ids))
		var data []storedResult
		if err:=db.Table(s.results).Select("job_id","payload").Where("job_id IN ?",ids[start:end]).Find(&data).Error;err!=nil{return nil,err}
		if len(data)!=end-start{return nil,errors.New("orchestration: canonical result missing")}
		for _,v:=range data{
			i,ok:=positions[v.JobID]
			if !ok||len(v.Payload)!=rows[i].ResultSize{return nil,errors.New("orchestration: canonical result size mismatch")}
			out[i].Payload=v.Payload
		}
	}
	return out,nil
}
