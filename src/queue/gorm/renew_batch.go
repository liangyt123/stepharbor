package gorm

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"stepharbor/src/queue"
)

// RenewBatch uses UPDATE RETURNING on PostgreSQL to obtain an exact set of
// renewed fences. Other dialects use a bounded transaction of individual
// fenced updates; no inference from aggregate RowsAffected is permitted.
func (s Store) RenewBatch(ctx context.Context,jobs []queue.Job,lease time.Duration)[]error{
	errs:=make([]error,len(jobs))
	t,err:=s.names()
	if err==nil&&(s.DB==nil||lease<time.Millisecond||lease>24*time.Hour){err=errors.New("queue gorm: invalid batch renewal")}
	if err!=nil{for i:=range errs{errs[i]=err};return errs}
	for start:=0;start<len(jobs);start+=64{
		end:=min(start+64,len(jobs))
		indices:=make([]int,0,end-start)
		for i:=start;i<end;i++{
			if jobs[i].ID==""||jobs[i].Fence==0{errs[i]=errors.New("queue gorm: invalid renewal job");continue}
			indices=append(indices,i)
		}
		if len(indices)==0{continue}
		if s.DB.Dialector.Name()=="postgres"{
			err=s.renewPostgres(ctx,t,jobs,indices,lease,errs)
		}else{
			err=s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
				for _,i:=range indices{
					now:=time.Now().UTC()
					r:=tx.Table(t.Jobs).Where("id = ? AND state = ? AND fence = ? AND lease_until > ?",jobs[i].ID,"running",jobs[i].Fence,now).Update("lease_until",now.Add(lease))
					if r.Error!=nil{return r.Error}
					if r.RowsAffected!=1{errs[i]=queue.ErrLeaseLost}
				}
				return nil
			})
		}
		if err!=nil{for _,i:=range indices{if errs[i]==nil{errs[i]=err}}}
	}
	return errs
}

func(s Store) renewPostgres(ctx context.Context,t queue.TableNames,jobs []queue.Job,indices []int,lease time.Duration,errs []error)error{
	type identity struct{ID string;Fence uint64}
	now:=time.Now().UTC()
	predicates:=make([]string,0,len(indices))
	args:=make([]any,0,3+len(indices)*2)
	args=append(args,now.Add(lease),"running",now)
	for _,i:=range indices{
		predicates=append(predicates,"(id = ? AND fence = ?)")
		args=append(args,jobs[i].ID,jobs[i].Fence)
	}
	// The table identifier has already been validated by names().
	sql:=fmt.Sprintf("UPDATE %q SET lease_until = ? WHERE state = ? AND lease_until > ? AND (%s) RETURNING id, fence",t.Jobs,strings.Join(predicates," OR "))
	var renewed []identity
	if err:=s.DB.WithContext(ctx).Raw(sql,args...).Scan(&renewed).Error;err!=nil{return err}
	ok:=make(map[identity]struct{},len(renewed))
	for _,v:=range renewed{ok[v]=struct{}{}}
	for _,i:=range indices{if _,found:=ok[identity{jobs[i].ID,jobs[i].Fence}];!found{errs[i]=queue.ErrLeaseLost}}
	return nil
}
