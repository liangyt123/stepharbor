package main

import gormeffects "github.com/liangyt123/stepharbor/plugins/storage/gorm"

import (
	"errors"

	"gorm.io/gorm"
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

var postReceipt = gormeffects.Effect(func(db *gorm.DB, rows []ledgerEntry) error {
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
