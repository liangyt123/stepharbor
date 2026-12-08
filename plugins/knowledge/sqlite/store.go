// Package knowledge provides a typed, scoped, append-only knowledge catalog.
// Applications own evidence validation, semantic relevance and replay policy.
package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/liangyt123/stepharbor/plugins/knowledge"
	_ "github.com/mattn/go-sqlite3"
)

const schema = `CREATE TABLE IF NOT EXISTS knowledge_records (
    catalog TEXT NOT NULL,
    scope TEXT NOT NULL,
    group_key TEXT NOT NULL,
    record_id TEXT NOT NULL,
    priority INTEGER NOT NULL,
    payload BLOB NOT NULL,
    PRIMARY KEY (catalog, scope, group_key, record_id)
);
CREATE INDEX IF NOT EXISTS knowledge_lookup ON knowledge_records
    (catalog, scope, group_key, priority DESC, record_id);
`

type Store struct{ db *sql.DB }

// Open owns a separate connection pool to an existing local database.
// No workflow storage or scheduling state is modified.
func Open(ctx context.Context, path string) (*Store, error) {
	if path == "" {
		return nil, fmt.Errorf("knowledge: database path required")
	}
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, "PRAGMA busy_timeout=5000"); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.ExecContext(ctx, schema); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// View keeps all reads inside one snapshot. Update commits all records
// together. Callbacks must not reenter the Store or perform external effects.
func (s *Store) View(ctx context.Context, read func(knowledge.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return read(transaction{tx: tx})
}

func (s *Store) Update(ctx context.Context, write func(knowledge.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := write(transaction{tx: tx, writable: true}); err != nil {
		return err
	}
	return tx.Commit()
}

var _ knowledge.Store = (*Store)(nil)

type transaction struct {
	tx       *sql.Tx
	writable bool
}

func (t transaction) Insert(ctx context.Context, catalog, scope string, row knowledge.RawRecord) error {
	if !t.writable {
		return fmt.Errorf("knowledge: read-only transaction")
	}
	if err := knowledge.ValidateInsert(catalog, scope, row); err != nil {
		return err
	}
	_, err := t.tx.ExecContext(ctx, `INSERT INTO knowledge_records
        (catalog, scope, group_key, record_id, priority, payload)
        VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`, catalog, scope, row.Group, row.ID, row.Priority, row.Payload)
	return err
}

func (t transaction) List(ctx context.Context, catalog, scope string, groups []string, limit int) ([]knowledge.RawRecord, error) {
	if err := knowledge.ValidateList(catalog, scope, groups, limit); err != nil {
		return nil, err
	}
	args := []any{catalog, scope}
	for _, group := range groups {
		args = append(args, group)
	}
	args = append(args, limit)
	query := "SELECT group_key, record_id, priority, payload FROM knowledge_records WHERE catalog=? AND scope=? AND group_key IN (" +
		strings.TrimSuffix(strings.Repeat("?,", len(groups)), ",") + ") ORDER BY priority DESC, record_id, group_key LIMIT ?"
	rows, err := t.tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []knowledge.RawRecord
	for rows.Next() {
		var row knowledge.RawRecord
		if err := rows.Scan(&row.Group, &row.ID, &row.Priority, &row.Payload); err != nil {
			return nil, err
		}
		if len(row.Payload) > knowledge.MaxPayload {
			return nil, fmt.Errorf("knowledge: stored payload exceeds limit")
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
