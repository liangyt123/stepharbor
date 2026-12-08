package orchestration

import . "github.com/liangyt123/stepharbor/src/orchestration"

import (
	"context"
	"errors"

	"github.com/liangyt123/stepharbor/src/queue"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var _ RetentionStore = (*SQL)(nil)

// ReleaseGroup deletes only orchestration metadata. SQL queue result rows
// remain available; the application can apply its own result retention
// after all referencing groups have been released. Failed parents can be
// replayed, so they are deliberately not eligible.
func (s *SQL) ReleaseGroup(ctx context.Context, g Group) (bool, error) {
	if !ValidGroupID(g.ID) || g.ParentID == "" || len(g.ParentID) > 128 {
		return false, errors.New("orchestration: invalid group identity")
	}
	released := false
	err := s.base.Transact(ctx, func(transaction queue.Transaction) error {
		tx, ok := transaction.(*gorm.DB)
		if !ok {
			return errors.New("orchestration: invalid transaction")
		}
		// SQLite needs a write lock before reading to serialize release with
		// concurrent terminal commits.
		if tx.Dialector.Name() == "sqlite" {
			if err := tx.Table(s.groups).Where("id = ?", g.ID).UpdateColumn("finished", gorm.Expr("finished")).Error; err != nil {
				return err
			}
		}
		var row groupRow
		err := tx.Table(s.groups).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", g.ID).Take(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if row.ParentID != g.ParentID {
			return errors.New("orchestration: parent identity mismatch")
		}
		if row.Expected < 1 || row.Expected > MaxChildren || row.Finished != row.Expected {
			return ErrGroupBusy
		}
		// The same group-to-parent lock ordering is used by terminal wakeup.
		// A completed parent cannot be replayed through the queue contract.
		var parent struct{ State string }
		err = tx.Table(s.jobs).Select("state").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", g.ParentID).Take(&parent).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrGroupBusy
		}
		if err != nil {
			return err
		}
		if parent.State != "done" {
			return ErrGroupBusy
		}
		// Do not delete group state if membership is inconsistent.
		var count int64
		if err := tx.Table(s.children).Where("group_id = ? AND terminal = ?", g.ID, true).Count(&count).Error; err != nil {
			return err
		}
		if count != int64(row.Expected) {
			return errors.New("orchestration: inconsistent terminal membership")
		}
		// Release from leaves upward. A terminal child can still own groups
		// with active descendants after an early join decision.
		var descendants int64
		members := tx.Table(s.children).Select("id").Where("group_id = ?", g.ID)
		if err := tx.Table(s.groups).Where("parent_id IN (?)", members).Count(&descendants).Error; err != nil {
			return err
		}
		if descendants != 0 {
			return ErrGroupBusy
		}
		result := tx.Table(s.children).Where("group_id = ?", g.ID).Delete(&childRow{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != count {
			return errors.New("orchestration: inconsistent membership")
		}
		result = tx.Table(s.groups).Where("id = ?", g.ID).Delete(&groupRow{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("orchestration: missing group")
		}
		released = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return released, nil
}
