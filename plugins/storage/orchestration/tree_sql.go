package orchestration

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/liangyt123/stepharbor/src/queue"
)

// treeCancellation retains the first reason independently of job state.
type treeCancellation struct {
	ID       string `gorm:"primaryKey;size:128"`
	Reason   string `gorm:"type:text;not null"`
	Finished bool   `gorm:"index;not null"`
}

func validTreeCancellation(id, kind, version, reason string) bool {
	return id != "" && len(id) <= 128 && !strings.HasPrefix(id, "child:") && !strings.HasPrefix(id, "dag:") &&
		kind != "" && len(kind) <= 255 && !strings.HasSuffix(kind, ".*") &&
		version != "" && len(version) <= 128 && reason != "" &&
		len(reason) <= 2048 && utf8.ValidString(reason)
}

// beginTreeCancellation serializes with fenced Spawn and terminal commits.
// A failed root retains its failure; a completed root is not cancelled.
func (s *SQL) beginTreeCancellation(ctx context.Context, id, kind, version, reason string) (treeCancellation, error) {
	var intent treeCancellation
	if !validTreeCancellation(id, kind, version, reason) {
		return intent, errors.New("orchestration: invalid root cancellation")
	}
	err := s.base.Transact(ctx, func(transaction queue.Transaction) error {
		tx, ok := transaction.(*gorm.DB)
		if !ok {
			return errors.New("orchestration: invalid transaction")
		}
		// SQLite has no SELECT FOR UPDATE; acquire its write lock first.
		if tx.Dialector.Name() == "sqlite" {
			if err := tx.Table(s.jobs).Where("id = ?", id).UpdateColumn("fence", gorm.Expr("fence")).Error; err != nil {
				return err
			}
		}
		var root struct{ State string }
		err := tx.Table(s.jobs).Select("state").
			Where("id = ? AND kind = ? AND version = ?", id, kind, version).
			Clauses(clause.Locking{Strength: "UPDATE"}).Take(&root).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return queue.ErrJobNotFound
		}
		if err != nil {
			return err
		}
		err = tx.Table(s.cancellations).Where("id = ?", id).Take(&intent).Error
		if err == nil {
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		switch root.State {
		case "ready", "running":
			if _, err := s.base.CancelJobsInTransaction(tx, []string{id}, reason); err != nil {
				return err
			}
		case "failed":
		default:
			return queue.ErrJobNotActive
		}
		intent = treeCancellation{ID: id, Reason: reason}
		return tx.Table(s.cancellations).Create(&intent).Error
	})
	if err == nil {
		s.base.Wakeup.NotifyResult(id)
	}
	return intent, err
}

func (s *SQL) finishTreeCancellation(ctx context.Context, id string) error {
	return s.base.DB.WithContext(ctx).Table(s.cancellations).
		Where("id = ?", id).Update("finished", true).Error
}

func (s *SQL) pendingTreeCancellations(ctx context.Context, after string) ([]treeCancellation, error) {
	var rows []treeCancellation
	err := s.base.DB.WithContext(ctx).Table(s.cancellations).
		Where("finished = ? AND id > ?", false, after).Order("id").
		Limit(treePageSize).Find(&rows).Error
	return rows, err
}
