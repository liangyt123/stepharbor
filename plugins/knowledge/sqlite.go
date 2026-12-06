// Package knowledge provides a typed, scoped, append-only knowledge catalog.
// Applications own evidence validation, semantic relevance and replay policy.
package knowledge

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	_ "github.com/mattn/go-sqlite3"
)

const maxPayload = 64 << 10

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
CREATE TABLE IF NOT EXISTS knowledge_migrations (
    name TEXT PRIMARY KEY
);`

type Store struct{ db *sql.DB }

// OpenSQLite owns a separate connection pool to an existing local database.
// No workflow storage or scheduling state is modified.
func OpenSQLite(ctx context.Context, path string) (*Store, error) {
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
func (s *Store) View(ctx context.Context, read func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return read(tx)
}

func (s *Store) Update(ctx context.Context, write func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := write(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Migrate records a caller-owned data conversion once, atomically with its
// writes. Failed migrations roll back and can be retried. Names must be stable
// and unique within the database.
func (s *Store) Migrate(ctx context.Context, name string, migrate func(*sql.Tx) error) error {
	if name == "" || migrate == nil {
		return fmt.Errorf("knowledge: invalid migration")
	}
	return s.Update(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "INSERT INTO knowledge_migrations(name) VALUES (?) ON CONFLICT DO NOTHING", name)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		return migrate(tx)
	})
}

type Record[T any] struct {
	Group    string
	ID       string
	Priority int
	Value    T
}

// Insert is first-write-wins on the full catalog/scope/group/ID key.
// IDs should be derived from stable content. It deliberately does not update
// existing evidence; applications must validate payloads before publication.
func Insert[T any](ctx context.Context, tx *sql.Tx, catalog, scope string, record Record[T]) error {
	if tx == nil || catalog == "" || scope == "" || record.Group == "" || record.ID == "" {
		return fmt.Errorf("knowledge: incomplete record key")
	}
	payload, err := json.Marshal(record.Value)
	if err != nil {
		return err
	}
	if len(payload) > maxPayload {
		return fmt.Errorf("knowledge: payload exceeds limit")
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO knowledge_records
        (catalog, scope, group_key, record_id, priority, payload)
        VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`, catalog, scope, record.Group, record.ID, record.Priority, payload)
	return err
}

// List selects bounded records in stable priority/ID/group order. Scope and
// catalog are mandatory; group matching is exact. Corrupt payloads fail
// closed. Results are advisory and do not certify the stored value.
func List[T any](ctx context.Context, tx *sql.Tx, catalog, scope string, groups []string, limit int) ([]Record[T], error) {
	if tx == nil || catalog == "" || scope == "" || len(groups) < 1 || len(groups) > 32 || limit < 1 || limit > 1000 {
		return nil, fmt.Errorf("knowledge: invalid lookup bounds")
	}
	args := []any{catalog, scope}
	for _, group := range groups {
		if group == "" {
			return nil, fmt.Errorf("knowledge: empty group")
		}
		args = append(args, group)
	}
	args = append(args, limit)
	query := "SELECT group_key, record_id, priority, payload FROM knowledge_records WHERE catalog=? AND scope=? AND group_key IN (" +
		strings.TrimSuffix(strings.Repeat("?,", len(groups)), ",") + ") ORDER BY priority DESC, record_id, group_key LIMIT ?"
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Record[T]
	for rows.Next() {
		var record Record[T]
		var payload []byte
		if err := rows.Scan(&record.Group, &record.ID, &record.Priority, &payload); err != nil {
			return nil, err
		}
		if len(payload) > maxPayload {
			return nil, fmt.Errorf("knowledge: stored payload exceeds limit")
		}
		if err := json.Unmarshal(payload, &record.Value); err != nil {
			return nil, fmt.Errorf("knowledge: invalid stored payload: %w", err)
		}
		out = append(out, record)
	}
	return out, rows.Err()
}
