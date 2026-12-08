package sqlbudget

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/liangyt123/stepharbor/src/budget"
	"regexp"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type SQL struct {
	db                    *gorm.DB
	ledgers, reservations string
}
type ledgerRow struct {
	ID   string `gorm:"primaryKey;size:128"`
	Data []byte `gorm:"not null"`
}
type reservationRow struct {
	LedgerID      string `gorm:"primaryKey;size:128"`
	ReservationID string `gorm:"primaryKey;size:128"`
	Data          []byte `gorm:"not null"`
}

func NewSQL(db *gorm.DB, prefix string) (*SQL, error) {
	if db == nil || !prefixPattern.MatchString(prefix) {
		return nil, budget.ErrInvalid
	}
	return &SQL{db, prefix + "_budget_ledgers", prefix + "_budget_reservations"}, nil
}

var _ budget.Store = (*SQL)(nil)

func (s *SQL) EnsureTables(ctx context.Context) error {
	db := s.db.WithContext(ctx)
	if err := db.Table(s.ledgers).AutoMigrate(&ledgerRow{}); err != nil {
		return err
	}
	return db.Table(s.reservations).AutoMigrate(&reservationRow{})
}
func (s *SQL) Create(ctx context.Context, id string, limit budget.Units) error {
	if !budget.ValidIdentity(id) || !limit.Valid() {
		return budget.ErrInvalid
	}
	raw, err := json.Marshal(budget.Snapshot{Limit: limit})
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Table(s.ledgers).Clauses(clause.OnConflict{DoNothing: true}).Create(&ledgerRow{ID: id, Data: raw}).Error; err != nil {
			return err
		}
		var row ledgerRow
		if err := tx.Table(s.ledgers).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).Take(&row).Error; err != nil {
			return err
		}
		var saved budget.Snapshot
		if err := json.Unmarshal(row.Data, &saved); err != nil {
			return err
		}
		if saved.Limit != limit {
			return budget.ErrConflict
		}
		return nil
	})
}
func (s *SQL) Snapshot(ctx context.Context, id string) (budget.Snapshot, error) {
	if !budget.ValidIdentity(id) {
		return budget.Snapshot{}, budget.ErrInvalid
	}
	var row ledgerRow
	err := s.db.WithContext(ctx).Table(s.ledgers).Where("id = ?", id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return budget.Snapshot{}, budget.ErrMissing
	}
	if err != nil {
		return budget.Snapshot{}, err
	}
	var out budget.Snapshot
	err = json.Unmarshal(row.Data, &out)
	return out, err
}
func (s *SQL) Reserve(ctx context.Context, id, key string, amount budget.Units) (budget.Reservation, error) {
	return s.change(ctx, id, key, budget.OpReserve, amount)
}
func (s *SQL) Settle(ctx context.Context, id, key string, actual budget.Units) (budget.Reservation, error) {
	return s.change(ctx, id, key, budget.OpSettle, actual)
}
func (s *SQL) Release(ctx context.Context, id, key string) (budget.Reservation, error) {
	return s.change(ctx, id, key, budget.OpRelease, budget.Units{})
}
func (s *SQL) change(ctx context.Context, id, key string, op budget.Operation, amount budget.Units) (budget.Reservation, error) {
	if err := budget.ValidateRequest(id, key, amount); err != nil {
		return budget.Reservation{}, err
	}
	var out budget.Reservation
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// SQLite does not support FOR UPDATE. Acquire its write lock
		// before reading the ledger to avoid a deferred read/write upgrade.
		if tx.Dialector.Name() == "sqlite" {
			if err := tx.Table(s.ledgers).Where("id = ?", id).UpdateColumn("data", gorm.Expr("data")).Error; err != nil {
				return err
			}
		}
		var row ledgerRow
		err := tx.Table(s.ledgers).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).Take(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return budget.ErrMissing
		}
		if err != nil {
			return err
		}
		var snapshot budget.Snapshot
		if err := json.Unmarshal(row.Data, &snapshot); err != nil {
			return err
		}
		var receipt reservationRow
		err = tx.Table(s.reservations).Clauses(clause.Locking{Strength: "UPDATE"}).Where("ledger_id = ? AND reservation_id = ?", id, key).Take(&receipt).Error
		var prior *budget.Reservation
		if err == nil {
			prior = &budget.Reservation{}
			if err := json.Unmarshal(receipt.Data, prior); err != nil {
				return err
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		next, r, err := budget.Mutate(snapshot, prior, op, amount)
		if err != nil {
			return err
		}
		out = r
		if prior != nil && *prior == r {
			return nil
		}
		snapshotData, err := json.Marshal(next)
		if err != nil {
			return err
		}
		receiptData, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if err := tx.Table(s.ledgers).Where("id = ?", id).UpdateColumn("data", snapshotData).Error; err != nil {
			return err
		}
		if prior == nil {
			return tx.Table(s.reservations).Create(&reservationRow{LedgerID: id, ReservationID: key, Data: receiptData}).Error
		}
		return tx.Table(s.reservations).Where("ledger_id = ? AND reservation_id = ?", id, key).UpdateColumn("data", receiptData).Error
	})
	if err != nil {
		return budget.Reservation{}, err
	}
	return out, nil
}

var prefixPattern = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]{0,39}$")
