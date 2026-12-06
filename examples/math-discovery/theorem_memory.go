package main

import (
	"context"
	"database/sql"
	"fmt"
	"sort"

	_ "github.com/mattn/go-sqlite3"
)

// An advisory index, never a substitute for a fresh proof check.
type ProofMemoryEntry struct {
	Statement  string
	Recipe     string
	Proved     bool
	Diagnostic string
	Auxiliary  *RememberedAuxiliary
}

const memorySchema = `CREATE TABLE IF NOT EXISTS math_proof_memory (
    environment TEXT NOT NULL,
    statement TEXT NOT NULL,
    recipe TEXT NOT NULL,
    proved INTEGER NOT NULL,
    diagnostic TEXT NOT NULL,
    PRIMARY KEY (environment, statement, recipe, proved)
)`

func openProofMemory(ctx context.Context, path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, "PRAGMA busy_timeout=5000"); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.ExecContext(ctx, memorySchema); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.ExecContext(ctx, auxiliaryMemorySchema); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func loadProofMemory(ctx context.Context, path, identity, statement string) ([]ProofMemoryEntry, error) {
	db, err := openProofMemory(ctx, path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	var out []ProofMemoryEntry
	seen := map[string]bool{}
	for _, target := range theoremTargets(statement) {
		if seen[target.Statement] {
			continue
		}
		seen[target.Statement] = true
		rows, err := db.QueryContext(ctx, `SELECT recipe, proved, diagnostic FROM math_proof_memory
            WHERE environment=? AND statement=? ORDER BY proved DESC, recipe LIMIT 8`, identity, target.Statement)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			entry := ProofMemoryEntry{Statement: target.Statement}
			if err := rows.Scan(&entry.Recipe, &entry.Proved, &entry.Diagnostic); err != nil {
				rows.Close()
				return nil, err
			}
			if _, err := recipeTactics(entry.Recipe); err == nil {
				out = append(out, entry)
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	auxiliaries, err := loadAuxiliaryMemory(ctx, db, identity, statement)
	if err != nil {
		return nil, err
	}
	return append(out, auxiliaries...), nil
}

func saveProofMemory(ctx context.Context, path, identity string, report TheoremReport) error {
	if report.Offline {
		return nil
	}
	db, err := openProofMemory(ctx, path)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, a := range report.Attempts {
		if a.Auxiliary != nil {
			if err := saveAuxiliaryMemory(ctx, tx, identity, report.Statement, *a.Auxiliary); err != nil {
				return err
			}
			continue
		}
		if a.Proof.Backend != "Mathlib" || (a.Proof.Status != "proved" && a.Proof.Status != "error") {
			continue
		}
		goal, err := theoremTarget(report.Statement, a.Target)
		if err != nil {
			return err
		}
		source, err := proofSource(goal, a.Recipe)
		if err != nil || source != a.Proof.Source || sourceDigest(source) != a.Proof.SourceSHA256 {
			return fmt.Errorf("invalid memory receipt")
		}
		diagnostic := []rune(a.Proof.Diagnostic)
		if _, err := tx.ExecContext(ctx, `INSERT INTO math_proof_memory (environment, statement, recipe, proved, diagnostic)
            VALUES (?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`, identity, goal, a.Recipe, a.Proof.Status == "proved", string(diagnostic[:min(len(diagnostic), 500)])); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func memoryForGoal(memory []ProofMemoryEntry, statement string) []ProofMemoryEntry {
	var out []ProofMemoryEntry
	for _, entry := range memory {
		if entry.Auxiliary == nil && entry.Statement == statement {
			out = append(out, entry)
		}
	}
	return out
}

func prioritizeRemembered(available []string, memory []ProofMemoryEntry) []string {
	// Promote only paths already authorized by this run.
	// Historical failures are advisory and never excluded.
	score := map[string]int{}
	for _, entry := range memory {
		if entry.Proved {
			score[entry.Recipe] = 1
		} else if score[entry.Recipe] == 0 {
			score[entry.Recipe] = -1
		}
	}
	sort.SliceStable(available, func(i, j int) bool {
		return score[available[i]] > score[available[j]]
	})
	return available
}
