// Package sqlite owns the file-backed SQLite application connection.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	sqliteDriver "github.com/libtnb/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/liangyt123/stepharbor"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	storagejoin "github.com/liangyt123/stepharbor/plugins/storage/orchestration"
)

// Storage opens and owns a local file database. Use a dedicated database file.
// The application closes the connection after workers and callers have stopped.
func Storage(path string) stepharbor.Storage {
	return stepharbor.CustomStorage(func(ctx context.Context) (stepharbor.StorageAdapter, error) {
		if strings.TrimSpace(path) == "" || strings.Contains(path, "?") || path == ":memory:" {
			return stepharbor.StorageAdapter{}, errors.New("stepharbor: SQLite requires a file path without DSN options")
		}
		return openOwnedSQLite(ctx, path+"?_busy_timeout=5000&_journal_mode=WAL")
	})
}

func openSQLiteDB(dsn string) (*gorm.DB, error) {
	return gorm.Open(sqliteDriver.Open(dsn), &gorm.Config{
		TranslateError: true,
		Logger:         logger.Default.LogMode(logger.Silent),
	})
}

func openOwnedSQLite(ctx context.Context, dsn string) (stepharbor.StorageAdapter, error) {
	db, err := openSQLiteDB(dsn)
	if err != nil {
		return stepharbor.StorageAdapter{}, err
	}
	conn, err := db.DB()
	if err != nil {
		return stepharbor.StorageAdapter{}, err
	}
	conn.SetMaxOpenConns(1)
	closeDB := func() error { return closeOwnedSQLite(conn) }
	b, err := storagejoin.OpenAdapter(ctx, gormqueue.Store{DB: db}, "application")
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
