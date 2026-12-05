package budget

import (
	"context"
	"encoding/json"
	"errors"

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
		return nil, ErrInvalid
	}
	return &SQL{db, prefix + "_budget_ledgers", prefix + "_budget_reservations"}, nil
}

var _ Store = (*SQL)(nil)

func (s *SQL) EnsureTables(ctx context.Context) error {
	db := s.db.WithContext(ctx)
	if err := db.Table(s.ledgers).AutoMigrate(&ledgerRow{}); err != nil {
		return err
	}
	return db.Table(s.reservations).AutoMigrate(&reservationRow{})
}
func (s *SQL) Create(ctx context.Context, id string, limit Units) error {
	if !identity.MatchString(id) || !limit.valid() {
		return ErrInvalid
	}
	raw, err := json.Marshal(Snapshot{Limit: limit})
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
		var saved Snapshot
		if err := json.Unmarshal(row.Data, &saved); err != nil {
			return err
		}
		if saved.Limit != limit {
			return ErrConflict
		}
		return nil
	})
}
func (s *SQL) Snapshot(ctx context.Context, id string) (Snapshot, error) {
	if !identity.MatchString(id) {
		return Snapshot{}, ErrInvalid
	}
	var row ledgerRow
	err := s.db.WithContext(ctx).Table(s.ledgers).Where("id = ?", id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Snapshot{}, ErrMissing
	}
	if err != nil {
		return Snapshot{}, err
	}
	var out Snapshot
	err = json.Unmarshal(row.Data, &out)
	return out, err
}
func (s *SQL) Reserve(ctx context.Context, id, key string, amount Units) (Reservation, error) {
	return s.change(ctx, id, key, opReserve, amount)
}
func (s *SQL) Settle(ctx context.Context, id, key string, actual Units) (Reservation, error) {
	return s.change(ctx, id, key, opSettle, actual)
}
func (s *SQL) Release(ctx context.Context, id, key string) (Reservation, error) {
	return s.change(ctx, id, key, opRelease, Units{})
}
func (s *SQL) change(ctx context.Context, id, key string, op operation, amount Units) (Reservation, error) {
	if err := check(id, key, amount); err != nil {
		return Reservation{}, err
	}
	var out Reservation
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
			return ErrMissing
		}
		if err != nil {
			return err
		}
		var snapshot Snapshot
		if err := json.Unmarshal(row.Data, &snapshot); err != nil {
			return err
		}
		var receipt reservationRow
		err = tx.Table(s.reservations).Clauses(clause.Locking{Strength: "UPDATE"}).Where("ledger_id = ? AND reservation_id = ?", id, key).Take(&receipt).Error
		var prior *Reservation
		if err == nil {
			prior = &Reservation{}
			if err := json.Unmarshal(receipt.Data, prior); err != nil {
				return err
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		next, r, err := mutate(snapshot, prior, op, amount)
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
		return Reservation{}, err
	}
	return out, nil
}
