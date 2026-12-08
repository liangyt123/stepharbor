package stepharbor

import (
	"errors"
	"github.com/liangyt123/stepharbor/src/queue"
)

// SubmitOption configures atomic admission without changing business input.
type SubmitOption struct {
	write func(queue.Transaction) error
}

// WithWrite enlists a storage-specific write in the admission transaction.
// The callback must not commit, reenter the application or perform external
// effects. It must reject an incompatible transaction before doing work.
func WithWrite(write func(queue.Transaction) error) SubmitOption {
	return SubmitOption{write: write}
}

func submissionEffect(options []SubmitOption) (func(queue.Transaction) error, error) {
	if len(options) == 0 {
		return nil, nil
	}
	if len(options) != 1 || options[0].write == nil {
		return nil, errors.New("stepharbor: exactly one nonnil transaction write required")
	}
	return options[0].write, nil
}
