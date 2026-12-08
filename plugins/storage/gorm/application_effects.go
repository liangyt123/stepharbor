package gorm

import (
	"errors"
	"github.com/liangyt123/stepharbor/src/queue"
	"gorm.io/gorm"
)

// Write adapts a typed GORM callback to a generic transaction write.
// It never invokes the callback on an incompatible transaction.
func Write(write func(*gorm.DB) error) func(queue.Transaction) error {
	if write == nil {
		return nil
	}
	return func(tx queue.Transaction) error {
		db, ok := tx.(*gorm.DB)
		if !ok || db == nil {
			return errors.New("gorm storage: write requires a GORM transaction")
		}
		return write(db)
	}
}

// Effect groups GORM writes into the enclosing durable transition.
func Effect[T any](write func(*gorm.DB, []T) error) func(T) *queue.GroupedEffect {
	if write == nil {
		panic("gorm storage: nil effect")
	}
	return queue.NewEffectGroup(func(tx queue.Transaction, rows []T) error {
		return Write(func(db *gorm.DB) error { return write(db, rows) })(tx)
	})
}
