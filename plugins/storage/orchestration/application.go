package orchestration

import (
	"context"

	"github.com/liangyt123/stepharbor"
	dagsql "github.com/liangyt123/stepharbor/plugins/storage/dagsql"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/queue"
)

// Storage borrows an existing GORM adapter. The caller owns the connection
// until the application closes. The join prefix is stable and queue-specific.
// Only the caller imports its selected SQL dialect driver.
func Storage(adapter gormqueue.Store, prefix string) stepharbor.Storage {
	return stepharbor.CustomStorage(func(ctx context.Context) (stepharbor.StorageAdapter, error) {
		return OpenAdapter(ctx, adapter, prefix)
	})
}

// OpenAdapter assembles the SQL transaction domain for a connection owner,
// including the optional DAG store. It does not take connection ownership.
func OpenAdapter(ctx context.Context, adapter gormqueue.Store, prefix string) (stepharbor.StorageAdapter, error) {
	base := adapter
	if base.Wakeup == nil {
		base.Wakeup = &queue.Wakeup{}
	}
	join, err := NewSQL(base, prefix)
	if err != nil {
		return stepharbor.StorageAdapter{}, err
	}
	if err := join.EnsureTables(ctx); err != nil {
		return stepharbor.StorageAdapter{}, err
	}
	graph := func(ctx context.Context) (dag.Store, error) {
		store, err := dagsql.New(base, prefix)
		if err != nil {
			return nil, err
		}
		if err := store.EnsureTables(ctx); err != nil {
			return nil, err
		}
		return store, nil
	}
	return stepharbor.StorageAdapter{Base: base, Child: join.ChildStore(), Join: join, Tree: join, OpenGraph: graph}, nil
}
