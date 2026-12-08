package stepharbor

import (
	"errors"

	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor/src/queue"
)

// SubmitOption configures admission without changing the business input.
type SubmitOption struct {
	sqlWrite func(*gorm.DB) error
}

// WithSQLWrite enlists database-only writes in the same transaction as
// admission. The callback must not commit, reenter the app or perform
// external effects. Unsupported stores reject it before invocation.
func WithSQLWrite(write func(*gorm.DB) error) SubmitOption {
	return SubmitOption{sqlWrite: write}
}

func submissionEffect(options []SubmitOption) (func(queue.Transaction) error, error) {
	if len(options) == 0 {
		return nil, nil
	}
	if len(options) != 1 || options[0].sqlWrite == nil {
		return nil, errors.New("stepharbor: exactly one nonnil SQL write required")
	}
	write := options[0].sqlWrite
	return func(tx queue.Transaction) error {
		db, ok := tx.(*gorm.DB)
		if !ok || db == nil {
			return errors.New("stepharbor: SQL submission requires a GORM transaction")
		}
		return write(db)
	}, nil
}
