package gorm

import (
	"context"
	"errors"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/liangyt123/stepharbor/src/queue"
)

var _ queue.TaskCanceller = Store{}

// CancelTask only accepts standalone task identities. Joined work must use
// the orchestration adapter so that terminal receipts remain consistent.
func (s Store) CancelTask(ctx context.Context, kind, version, id, reason string) error {
	if s.DB == nil || id == "" || len(id) > 128 || strings.HasPrefix(id, "child:") || strings.HasPrefix(id, "dag:") || kind == "" || strings.HasSuffix(kind, ".*") || version == "" || reason == "" || len(reason) > 2048 {
		return errors.New("queue gorm: invalid standalone cancellation")
	}
	tables, err := s.names()
	if err != nil {
		return err
	}
	err = s.Transact(ctx, func(transaction queue.Transaction) error {
		tx, err := gormTx(transaction)
		if err != nil {
			return err
		}
		var row jobRow
		err = tx.Table(tables.Jobs).Select("id", "state", "wait_key").Where("id = ? AND kind = ? AND version = ?", id, kind, version).Clauses(clause.Locking{Strength: "UPDATE"}).Take(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return queue.ErrJobNotFound
		}
		if err != nil {
			return err
		}
		if row.State == "cancelled" {
			return nil
		}
		if row.WaitKey != "" || (row.State != "ready" && row.State != "running") {
			return queue.ErrJobNotActive
		}
		_, err = s.CancelJobsInTransaction(transaction, []string{id}, reason)
		return err
	})
	if err == nil {
		s.Wakeup.NotifyResult(id)
	}
	return err
}
