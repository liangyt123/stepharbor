package main

import (
	"context"
	"database/sql"
	"fmt"
	"sort"

	"stepharbor/plugins/knowledge"
)

// An advisory index, never a substitute for a fresh proof check.
type ProofMemoryEntry struct {
	Statement  string
	Recipe     string
	Proved     bool
	Diagnostic string
	Auxiliary  *RememberedAuxiliary
}

const proofCatalog = "math-proof-v1"
const auxiliaryCatalog = "math-auxiliary-v1"

func openProofMemory(ctx context.Context, path string) (*knowledge.Store, error) {
	store, err := knowledge.OpenSQLite(ctx, path)
	if err != nil {
		return nil, err
	}
	if err := store.Migrate(ctx, "math-memory-v1", func(tx *sql.Tx) error {
		return migrateMathMemory(ctx, tx)
	}); err != nil {
		store.Close()
		return nil, err
	}
	return store, nil
}

func loadProofMemory(ctx context.Context, path, identity, statement string) ([]ProofMemoryEntry, error) {
	db, err := openProofMemory(ctx, path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	var out []ProofMemoryEntry
	err = db.View(ctx, func(tx *sql.Tx) error {
		seen := map[string]bool{}
		for _, target := range theoremTargets(statement) {
			if seen[target.Statement] {
				continue
			}
			seen[target.Statement] = true
			records, err := knowledge.List[ProofMemoryEntry](ctx, tx, proofCatalog, identity, []string{target.Statement}, 8)
			if err != nil {
				return err
			}
			for _, record := range records {
				entry := record.Value
				if entry.Statement != target.Statement || entry.Auxiliary != nil {
					continue
				}
				if _, err := recipeTactics(entry.Recipe); err == nil {
					out = append(out, entry)
				}
			}
		}
		auxiliaries, err := loadAuxiliaryMemory(ctx, tx, identity, statement)
		out = append(out, auxiliaries...)
		return err
	})
	return out, err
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
	return db.Update(ctx, func(tx *sql.Tx) error {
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
			entry := ProofMemoryEntry{Statement: goal, Recipe: a.Recipe, Proved: a.Proof.Status == "proved", Diagnostic: string(diagnostic[:min(len(diagnostic), 500)])}
			if err := putProofMemory(ctx, tx, identity, entry); err != nil {
				return err
			}
		}
		return nil
	})
}

func putProofMemory(ctx context.Context, tx *sql.Tx, identity string, entry ProofMemoryEntry) error {
	priority := 0
	if entry.Proved {
		priority = 1
	}
	return knowledge.Insert(ctx, tx, proofCatalog, identity, knowledge.Record[ProofMemoryEntry]{
		Group: entry.Statement, ID: fmt.Sprintf("%s/%t", entry.Recipe, entry.Proved), Priority: priority, Value: entry,
	})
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
