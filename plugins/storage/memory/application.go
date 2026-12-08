package memory

import (
	"context"

	"github.com/liangyt123/stepharbor"
)

// Storage opens a private native transaction domain for an application.
// Each Open starts empty. No SQL, Redis or external server is involved.
func Storage() stepharbor.Storage {
	return stepharbor.CustomStorage(func(ctx context.Context) (stepharbor.StorageAdapter, error) {
		if err := ctx.Err(); err != nil {
			return stepharbor.StorageAdapter{}, err
		}
		base, err := New()
		if err != nil {
			return stepharbor.StorageAdapter{}, err
		}
		join := base.Joins()
		return stepharbor.StorageAdapter{
			Base: base, Child: join.ChildStore(), Join: join, Tree: join,
			Graph: base.Graphs(),
		}, nil
	})
}
