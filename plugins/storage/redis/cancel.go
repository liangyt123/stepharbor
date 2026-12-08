package redis

import (
	"context"
	"errors"
	"strings"

	"github.com/liangyt123/stepharbor/src/queue"
)

var _ queue.TaskCanceller = Store{}

// CancelTask uses the same atomic state and index updates as group cancellation.
func (s Store) CancelTask(ctx context.Context, kind, version, id, reason string) error {
	if !validText(id, 128) || strings.HasPrefix(id, "child:") || !validText(kind, 255) || strings.HasSuffix(kind, ".*") || !validText(version, 128) || !validText(reason, 2048) {
		return errors.New("queue redis: invalid standalone cancellation")
	}
	reply, err := s.run(ctx, "cancel_task", request{ID: id, Kind: kind, Version: version, Cause: reason})
	if err != nil {
		return err
	}
	switch reply {
	case int64(0):
		return queue.ErrJobNotFound
	case int64(1):
		s.Wakeup.NotifyResult(id)
		s.Wakeup.Notify()
		return nil
	case int64(2):
		return queue.ErrJobNotActive
	default:
		return errors.New("queue redis: invalid cancellation response")
	}
}
