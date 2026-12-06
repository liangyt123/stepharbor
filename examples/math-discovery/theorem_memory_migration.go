package main

import (
	"context"
	"database/sql"
	"encoding/json"
)

// The legacy math-only schema is kept for one-way migration and rollback
// inspection. New writes use the shared catalog only.
const memorySchema = `CREATE TABLE IF NOT EXISTS math_proof_memory (
    environment TEXT NOT NULL,
    statement TEXT NOT NULL,
    recipe TEXT NOT NULL,
    proved INTEGER NOT NULL,
    diagnostic TEXT NOT NULL,
    PRIMARY KEY (environment, statement, recipe, proved)
)`

const auxiliaryMemorySchema = `CREATE TABLE IF NOT EXISTS math_auxiliary_memory (
    environment TEXT NOT NULL,
    id TEXT NOT NULL,
    domain TEXT NOT NULL,
    statement TEXT NOT NULL,
    origin TEXT NOT NULL,
    proposal TEXT NOT NULL,
    source_hash TEXT NOT NULL,
    PRIMARY KEY (environment, id)
)`

func legacyTable(ctx context.Context, tx *sql.Tx, name string) (bool, error) {
	var exists bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name=?)", name).Scan(&exists)
	return exists, err
}

func migrateMathMemory(ctx context.Context, tx *sql.Tx) error {
	exists, err := legacyTable(ctx, tx, "math_proof_memory")
	if err != nil {
		return err
	}
	if exists {
		rows, err := tx.QueryContext(ctx, "SELECT environment, statement, recipe, proved, diagnostic FROM math_proof_memory")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var scope string
			var entry ProofMemoryEntry
			if err := rows.Scan(&scope, &entry.Statement, &entry.Recipe, &entry.Proved, &entry.Diagnostic); err != nil {
				return err
			}
			if err := putProofMemory(ctx, tx, scope, entry); err != nil {
				return err
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
	}
	exists, err = legacyTable(ctx, tx, "math_auxiliary_memory")
	if err != nil || !exists {
		return err
	}
	rows, err := tx.QueryContext(ctx, "SELECT environment, id, statement, origin, proposal, source_hash FROM math_auxiliary_memory")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var scope, statement, raw string
		var item RememberedAuxiliary
		if err := rows.Scan(&scope, &item.ID, &statement, &item.Origin, &raw, &item.SourceHash); err != nil {
			return err
		}
		// Legacy malformed proposals were already excluded from retrieval.
		if len(raw) > 2048 || json.Unmarshal([]byte(raw), &item.Proposal) != nil {
			continue
		}
		if err := putAuxiliaryMemory(ctx, tx, scope, statement, item); err != nil {
			return err
		}
	}
	return rows.Err()
}
