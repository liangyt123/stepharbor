package stepharbor

import (
	"errors"

	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor/src/queue"
)

// SQLEffect groups database-only writes with a workflow transition using the
// existing effect engine. Reuse the factory across jobs. The supplied GORM
// transaction is the only transaction the handler may use. Redis does not
// support arbitrary SQL effects.
func SQLEffect[T any](write func(*gorm.DB, []T) error) func(T) *queue.GroupedEffect {
	if write == nil {
		panic("stepharbor: nil SQL effect")
	}
	return queue.NewEffectGroup(func(tx queue.Transaction, rows []T) error {
		db, ok := tx.(*gorm.DB)
		if !ok {
			return errors.New("stepharbor: SQL effect requires a GORM transaction")
		}
		return write(db, rows)
	})
}
