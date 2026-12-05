package gorm

import (
	"context"
	"fmt"
	"sort"
	"time"

	"stepharbor/src/queue"
)

// claimPostgres locks and updates a bounded set in a single statement.
// The statement's implicit transaction holds the picked row locks until the
// UPDATE completes. The returned rows contain the newly acquired fences.
func(s Store) claimPostgres(ctx context.Context,t queue.TableNames,kind,version string,limit int,lease time.Duration)([]queue.Job,error){
	now:=time.Now().UTC()
	predicate,arg:=kindPredicate(kind)
	// Table names have passed names() identifier validation; quote them
	// to preserve case and avoid reserved words.
	table:=fmt.Sprintf("%q",t.Jobs)
	query:=fmt.Sprintf(`
WITH picked AS MATERIALIZED (
 SELECT id, fence, state FROM %[1]s
 WHERE %[2]s AND version = ?
 AND ((state = ? AND ready_at <= ?) OR (state = ? AND lease_until <= ?))
 ORDER BY ready_at, id LIMIT ? FOR UPDATE SKIP LOCKED
)
UPDATE %[1]s AS j
 SET state = 'running', fence = j.fence + 1,
     attempt = j.attempt + 1, lease_until = ?
 FROM picked
 WHERE j.id = picked.id AND j.fence = picked.fence AND j.state = picked.state
 RETURNING j.*
`,table,predicate)
	var rows []jobRow
	if err:=s.DB.WithContext(ctx).Raw(query,arg,version,"ready",now,"running",now,limit,now.Add(lease)).Scan(&rows).Error;err!=nil{return nil,err}
	// RETURNING has no ordering guarantee. Preserve the ordinary claim order.
	sort.Slice(rows,func(i,j int)bool{
		if rows[i].ReadyAt.Equal(rows[j].ReadyAt){return rows[i].ID<rows[j].ID}
		return rows[i].ReadyAt.Before(rows[j].ReadyAt)
	})
	jobs:=make([]queue.Job,0,len(rows))
	for _,row:=range rows{jobs=append(jobs,rowToJob(row))}
	return jobs,nil
}
