package stepharbor

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/liangyt123/stepharbor/src/dag"
	dagsql "github.com/liangyt123/stepharbor/src/dag/sql"
	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/queue"
	gormqueue "github.com/liangyt123/stepharbor/src/queue/gorm"
	redisqueue "github.com/liangyt123/stepharbor/src/queue/redis"
)

// Storage describes one transaction domain. Its zero value is invalid.
type Storage struct {
	open func(context.Context) (backend, error)
}

// DurableStore is the base persistence contract required by typed handles.
// Implementations must preserve fenced updates and atomic transactions.
type DurableStore interface {
	queue.Store
	queue.Events
	queue.ResultReader
	queue.JobInspector
	queue.RecoveryStore
	queue.TaskCanceller
}

type backend struct {
	base  DurableStore
	child queue.Store
	join  orchestration.JoinReader
	tree  orchestration.TreeLifecycle
	graph func(context.Context) (dag.Store, error)
	close func() error
}

// StorageAdapter supplies one initialized transaction domain. Base and Child
// must share atomic spawn, event and receipt semantics with Join and Tree.
// Close is optional; when supplied, ownership transfers to the application.
type StorageAdapter struct {
	Base  DurableStore
	Child queue.Store
	Join  orchestration.JoinReader
	Tree  orchestration.TreeLifecycle
	// Graph is optional. It must share the Base transaction domain.
	Graph dag.Store
	Close func() error
}

// CustomStorage opens a third-party adapter through the same runtime used by
// built-in backends. The opener must clean up on error. Interface presence
// alone does not prove durability: adapters must pass backend contract tests.
func CustomStorage(open func(context.Context) (StorageAdapter, error)) Storage {
	return Storage{open: func(ctx context.Context) (backend, error) {
		if open == nil {
			return backend{}, errors.New("stepharbor: storage opener is required")
		}
		adapter, err := open(ctx)
		if err != nil {
			return backend{}, err
		}
		if adapter.Base == nil || adapter.Child == nil || adapter.Join == nil || adapter.Tree == nil {
			err := errors.New("stepharbor: storage requires base, child, join and tree capabilities")
			if adapter.Close != nil {
				err = errors.Join(err, adapter.Close())
			}
			return backend{}, err
		}
		b := backend{base: adapter.Base, child: adapter.Child, join: adapter.Join, tree: adapter.Tree, close: adapter.Close}
		if adapter.Graph != nil {
			b.graph = func(context.Context) (dag.Store, error) { return adapter.Graph, nil }
		}
		return b, nil
	}}
}

// SQLite opens and owns a local file database. Use a dedicated database file.
// The application closes the connection after workers and callers have stopped.
func SQLite(path string) Storage {
	return Storage{open: func(ctx context.Context) (backend, error) {
		if strings.TrimSpace(path) == "" || strings.Contains(path, "?") || path == ":memory:" {
			return backend{}, errors.New("stepharbor: SQLite requires a file path without DSN options")
		}
		return openOwnedSQLite(ctx, path+"?_busy_timeout=5000&_journal_mode=WAL", false)
	}}
}

var memorySequence atomic.Uint64

// Memory owns a private, process-local SQLite database. It reuses
// the same worker, fencing, joins, DAG and event contracts as SQL.
// Every Open starts empty; Close or process exit discards the data.
func Memory() Storage {
	return Storage{open: func(ctx context.Context) (backend, error) {
		name := strconv.FormatUint(memorySequence.Add(1), 10)
		return openOwnedSQLite(ctx, "file:stepharbor-memory-"+name+"?mode=memory&cache=shared&_busy_timeout=5000&_journal_mode=MEMORY", true)
	}}
}

func openOwnedSQLite(ctx context.Context, dsn string, memory bool) (backend, error) {
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return backend{}, err
	}
	conn, err := db.DB()
	if err != nil {
		return backend{}, err
	}
	conn.SetMaxOpenConns(1)
	closeDB := func() error { return closeOwnedSQLite(conn) }
	if memory {
		// A borrowed anchor keeps the named database alive even
		// if database/sql discards a cancelled execution connection.
		// Exactly one other connection is available for execution.
		conn.SetMaxOpenConns(2)
		anchor, err := conn.Conn(ctx)
		if err != nil {
			return backend{}, errors.Join(err, conn.Close())
		}
		closeDB = func() error { return errors.Join(closeOwnedSQLite(conn), anchor.Close()) }
	}
	b, err := SQL(gormqueue.Store{DB: db}, "application").open(ctx)
	if err != nil {
		return backend{}, errors.Join(err, closeDB())
	}
	b.close = closeDB
	return b, nil
}

// closeOwnedSQLite is called only after the application's workers and
// handle operations have joined, or during failed initialization. SQLite
// owns a single execution connection (plus an idle memory anchor, if any). database/sql may still be rolling back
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
func SQL(adapter gormqueue.Store, prefix string) Storage {
	return Storage{open: func(ctx context.Context) (backend, error) {
		base := adapter
		if base.Wakeup == nil {
			base.Wakeup = &queue.Wakeup{}
		}
		join, err := orchestration.NewSQL(base, prefix)
		if err != nil {
			return backend{}, err
		}
		if err := join.EnsureTables(ctx); err != nil {
			return backend{}, err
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
		return backend{base: base, child: join.ChildStore(), join: join, tree: join, graph: graph}, nil
	}}
}

// Redis borrows a standalone Redis adapter. Use a stable, dedicated prefix,
// persistence and noeviction. The caller owns the client connection.
func Redis(adapter redisqueue.Store) Storage {
	return Storage{open: func(ctx context.Context) (backend, error) {
		base := adapter
		if base.Client == nil || strings.TrimSpace(base.Prefix) == "" {
			return backend{}, errors.New("stepharbor: Redis client and prefix are required")
		}
		if err := base.Client.Ping(ctx).Err(); err != nil {
			return backend{}, err
		}
		if base.Wakeup == nil {
			base.Wakeup = &queue.Wakeup{}
		}
		join := orchestration.Redis{Base: base}
		graph := func(context.Context) (dag.Store, error) { return redisqueue.NewGraphStore(base) }
		return backend{base: base, child: join.ChildStore(), join: join, tree: join, graph: graph}, nil
	}}
}
