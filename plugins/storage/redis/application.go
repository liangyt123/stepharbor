package redis

import (
	"context"
	"errors"
	"strings"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/queue"
)

// Storage borrows a standalone Redis adapter. Use a stable dedicated prefix,
// persistence and noeviction. The caller owns the client connection.
func Storage(adapter Store) stepharbor.Storage {
	return stepharbor.CustomStorage(func(ctx context.Context) (stepharbor.StorageAdapter, error) {
		base := adapter
		if base.Client == nil || strings.TrimSpace(base.Prefix) == "" {
			return stepharbor.StorageAdapter{}, errors.New("stepharbor: Redis client and prefix are required")
		}
		if err := base.Client.Ping(ctx).Err(); err != nil {
			return stepharbor.StorageAdapter{}, err
		}
		if base.Wakeup == nil {
			base.Wakeup = &queue.Wakeup{}
		}
		join := JoinStore{Base: base}
		return stepharbor.StorageAdapter{
			Base: base, Child: join.ChildStore(), Join: join, Tree: join,
			OpenGraph: func(context.Context) (dag.Store, error) { return NewGraphStore(base) },
		}, nil
	})
}
