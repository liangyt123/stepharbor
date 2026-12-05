package gorm

import (
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"stepharbor/src/queue"
)

// fencedUpdate bypasses GORM's model update/reflect pipeline while preserving
// its connection, transaction, dialect quoting and placeholder binding.
// SET fragments are fixed internal SQL, not caller-supplied identifiers.
// Table names are validated by Store.names and quoted by GORM.
func fencedUpdate(tx *gorm.DB,table,set string,values []any,job queue.Job,now time.Time)*gorm.DB{
	args:=make([]any,0,len(values)+5)
	args=append(args,clause.Table{Name:table})
	args=append(args,values...)
	args=append(args,job.ID,"running",job.Fence,now)
	return tx.Exec("UPDATE ? SET "+set+" WHERE id = ? AND state = ? AND fence = ? AND lease_until > ?",args...)
}
