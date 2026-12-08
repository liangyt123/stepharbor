package stepharbor

import (
	"errors"

	"github.com/liangyt123/stepharbor/src/queue"
)

// TransactionWrite joins one application-owned write to durable admission.
// It must use only the supplied transaction.
type TransactionWrite func(queue.Transaction) error

func submissionEffect(writes []TransactionWrite) (TransactionWrite, error) {
	if len(writes) == 0 {
		return nil, nil
	}
	if len(writes) != 1 || writes[0] == nil {
		return nil, errors.New("stepharbor: exactly one nonnil transaction write required")
	}
	return writes[0], nil
}
