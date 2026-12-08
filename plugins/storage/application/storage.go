package appstorage

import (
	"context"
	"database/sql"
	"errors"
	"github.com/liangyt123/stepharbor"
	storagejoin "github.com/liangyt123/stepharbor/plugins/storage/orchestration"
	"strings"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	dagsql "github.com/liangyt123/stepharbor/plugins/storage/dagsql"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	memoryqueue "github.com/liangyt123/stepharbor/plugins/storage/memory"
	redisqueue "github.com/liangyt123/stepharbor/plugins/storage/redis"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/queue"
)

// assemble uses the same join implementation for spawn and tree lifecycle
// across built-in backends. Graph creation and connection ownership remain
// specific to the backend.
func assemble(base stepharbor.DurableStore, child queue.Store, join interface {
	orchestration.SpawnBackend
	orchestration.TreeLifecycle
}) stepharbor.StorageAdapter {
	return stepharbor.StorageAdapter{Base: base, Child: child, Join: join, Tree: join}
}

// SQLite opens and owns a local file database. Use a dedicated database file.
// The application closes the connection after workers and callers have stopped.
func SQLite(path string) stepharbor.Storage {
	return stepharbor.CustomStorage(func(ctx context.Context) (stepharbor.StorageAdapter, error) {
		if strings.TrimSpace(path) == "" || strings.Contains(path, "?") || path == ":memory:" {
			return stepharbor.StorageAdapter{}, errors.New("stepharbor: SQLite requires a file path without DSN options")
		}
		return openOwnedSQLite(ctx, path+"?_busy_timeout=5000&_journal_mode=WAL")
	})
}

// Memory owns a private, process-local native transactional store.
// Every Open starts empty; Close or process exit discards the data.
func Memory() stepharbor.Storage {
	return stepharbor.CustomStorage(func(ctx context.Context) (stepharbor.StorageAdapter, error) {
		if err := ctx.Err(); err != nil {
			return stepharbor.StorageAdapter{}, err
		}
		base, err := memoryqueue.New()
		if err != nil {
			return stepharbor.StorageAdapter{}, err
		}
		join := base.Joins()
		adapter := assemble(base, join.ChildStore(), join)
		adapter.Graph = base.Graphs()
		return adapter, nil
	})
}

func openOwnedSQLite(ctx context.Context, dsn string) (stepharbor.StorageAdapter, error) {
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return stepharbor.StorageAdapter{}, err
	}
	conn, err := db.DB()
	if err != nil {
		return stepharbor.StorageAdapter{}, err
	}
	conn.SetMaxOpenConns(1)
	closeDB := func() error { return closeOwnedSQLite(conn) }
	b, err := openSQL(ctx, gormqueue.Store{DB: db}, "application")
	if err != nil {
		return stepharbor.StorageAdapter{}, errors.Join(err, closeDB())
	}
	b.Close = closeDB
	return b, nil
}

// closeOwnedSQLite is called only after the application's workers and
// handle operations have joined, or during failed initialization. SQLite
// owns a single execution connection. database/sql may still be rolling back
// a cancelled transaction in its own goroutine after GORM has returned
// ErrTxDone; DB.Close closes idle connections but does not join that
// rollback. Acquire the sole connection to wait for rollback and any
// discarded driver's Close, then return it and close the pool.
func closeOwnedSQLite(db *sql.DB) error {
	conn, err := db.Conn(context.Background())
	if err != nil {
		return errors.Join(err, db.Close())
	}
	return errors.Join(conn.Close(), db.Close())
}

// SQL borrows an existing GORM adapter (SQLite, PostgreSQL or MySQL).
// The caller owns its database connection and must keep it open until Close.
// The join prefix must be stable across restarts and unique to this queue.
func SQL(adapter gormqueue.Store, prefix string) stepharbor.Storage {
	return stepharbor.CustomStorage(func(ctx context.Context) (stepharbor.StorageAdapter, error) { return openSQL(ctx, adapter, prefix) })
}

func openSQL(ctx context.Context, adapter gormqueue.Store, prefix string) (stepharbor.StorageAdapter, error) {
	base := adapter
	if base.Wakeup == nil {
		base.Wakeup = &queue.Wakeup{}
	}
	join, err := storagejoin.NewSQL(base, prefix)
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
	result := assemble(base, join.ChildStore(), join)
	result.OpenGraph = graph
	return result, nil
}

// Redis borrows a standalone Redis adapter. Use a stable, dedicated prefix,
// persistence and noeviction. The caller owns the client connection.
func Redis(adapter redisqueue.Store) stepharbor.Storage {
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
		join := storagejoin.Redis{Base: base}
		graph := func(context.Context) (dag.Store, error) { return redisqueue.NewGraphStore(base) }
		result := assemble(base, join.ChildStore(), join)
		result.OpenGraph = graph
		return result, nil
	})
}
