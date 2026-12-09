package sqlite

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"path/filepath"
	"sync"
	"testing"
	"time"

	moderncsqlite "modernc.org/sqlite"
)

// Wrap the real SQLite driver to hold the asynchronous database/sql rollback
// at a known point. The pool still owns exactly one connection.
type rollbackConnector struct {
	path    string
	entered chan struct{}
	release chan struct{}
}

func (c rollbackConnector) Driver() driver.Driver { return &moderncsqlite.Driver{} }

func (c rollbackConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.Driver().Open(c.path)
	if err != nil {
		return nil, err
	}
	return rollbackConn{Conn: conn, entered: c.entered, release: c.release}, nil
}

type rollbackConn struct {
	driver.Conn
	entered, release chan struct{}
}

func (c rollbackConn) Begin() (driver.Tx, error) {
	tx, err := c.Conn.Begin()
	if err != nil {
		return nil, err
	}
	return rollbackTx{Tx: tx, entered: c.entered, release: c.release}, nil
}

type rollbackTx struct {
	driver.Tx
	entered, release chan struct{}
}

func (tx rollbackTx) Rollback() error {
	close(tx.entered)
	<-tx.release
	return tx.Tx.Rollback()
}

func TestOwnedSQLiteCloseWaitsForRollback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := rollbackConnector{
		path:    filepath.Join(t.TempDir(), "rollback.db") + "?_pragma=journal_mode(WAL)",
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	db := sql.OpenDB(c)
	db.SetMaxOpenConns(1)
	defer db.Close()
	var once sync.Once
	release := func() { once.Do(func() { close(c.release) }) }
	defer release()
	txCtx, stop := context.WithCancel(ctx)
	defer stop()
	tx, err := db.BeginTx(txCtx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(txCtx, "CREATE TABLE fixture (id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	stop()
	select {
	case <-c.entered:
	case <-ctx.Done():
		t.Fatal("cancelled transaction did not enter rollback")
	}
	// The cancellation goroutine owns rollback now. A second Rollback
	// returns ErrTxDone even though the driver is still busy.
	if err := tx.Rollback(); err != sql.ErrTxDone {
		t.Fatalf("rollback result: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- closeOwnedSQLite(db) }()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for db.Stats().WaitCount == 0 {
		select {
		case err := <-done:
			t.Fatalf("close returned before rollback completed: %v", err)
		case <-ctx.Done():
			t.Fatal("close did not wait for sole connection")
		case <-ticker.C:
		}
	}
	select {
	case err := <-done:
		t.Fatalf("close returned with driver rollback blocked: %v", err)
	default:
	}
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("close did not finish after rollback")
	}
	if stats := db.Stats(); stats.OpenConnections != 0 || stats.InUse != 0 {
		t.Fatalf("connection survived close: %+v", stats)
	}
}
