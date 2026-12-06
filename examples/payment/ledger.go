package main

import (
	"errors"

	"gorm.io/gorm"

	"stepharbor/src/queue"
)

// Amounts are integer minor units. This is a single-entry receipt journal,
// not a production double-entry accounting system.
type ledgerEntry struct {
	ID       string `gorm:"primaryKey"`
	OrderID  string
	Currency string
	Amount   int64
	Kind     string
}

var postReceipt = queue.NewEffectGroup(func(tx queue.Transaction, rows []ledgerEntry) error {
	db, ok := tx.(*gorm.DB)
	if !ok {
		return errors.New("payment receipts require SQL transactions")
	}
	for _, row := range rows {
		var old ledgerEntry
		err := db.First(&old, "id = ?", row.ID).Error
		if err == nil {
			if old != row {
				return errors.New("ledger receipt identity conflict")
			}
			continue
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := db.Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
})
