package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Only structured proposals are persisted, never executable source. The
// source hash identifies the previously checked proof, but a new run must
// reconstruct it and obtain a fresh Lean receipt before using the lemma.
type RememberedAuxiliary struct {
	ID         string
	Origin     string
	Proposal   AuxiliaryProposal
	SourceHash string
}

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

func saveAuxiliaryMemory(ctx context.Context, tx *sql.Tx, identity, origin string, receipt AuxiliaryReceipt) error {
	if receipt.Proof.Status != "proved" || receipt.Proof.Backend != "Mathlib" {
		return nil
	}
	source, err := auxiliaryProofSource(receipt.Proposal)
	if err != nil || receipt.NodeID == "" || source != receipt.Proof.Source || sourceDigest(source) != receipt.Proof.SourceSHA256 {
		return fmt.Errorf("invalid auxiliary memory receipt")
	}
	statement, err := auxiliaryStatement(receipt.Proposal)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(receipt.Proposal)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO math_auxiliary_memory
        (environment, id, domain, statement, origin, proposal, source_hash)
        VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
		identity, sourceDigest(string(raw)), receipt.Proposal.Domain, statement, origin, string(raw), receipt.Proof.SourceSHA256)
	return err
}

// A bounded, deliberately simple lexical matcher. It does not establish
// semantic relevance; the current theorem must still be independently proved.
func auxiliaryRelevance(goal, lemma, domain string) int {
	if domain == "Nat" && !strings.Contains(goal, "ℕ") && !strings.Contains(goal, "Nat") {
		return 0
	}
	if domain == "Int" && !strings.Contains(goal, "ℤ") && !strings.Contains(goal, "Int") {
		return 0
	}
	score := 0
	for _, op := range []string{"+", "-", "*", "^"} {
		if strings.Contains(goal, op) && strings.Contains(lemma, op) {
			score++
		}
	}
	return score
}

func loadAuxiliaryMemory(ctx context.Context, db *sql.DB, identity, goal string) ([]ProofMemoryEntry, error) {
	if len(theoremTargets(goal)) != 1 {
		return nil, nil // auxiliary composition currently supports unsplit goals
	}
	rows, err := db.QueryContext(ctx, `SELECT id, statement, origin, proposal, source_hash FROM math_auxiliary_memory
        WHERE environment=? AND ((domain='Nat' AND ?) OR (domain='Int' AND ?))
        ORDER BY id LIMIT 128`, identity, strings.Contains(goal, "ℕ") || strings.Contains(goal, "Nat"), strings.Contains(goal, "ℤ") || strings.Contains(goal, "Int"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type ranked struct {
		entry ProofMemoryEntry
		score int
	}
	var matches []ranked
	for rows.Next() {
		var item RememberedAuxiliary
		var statement, raw string
		if err := rows.Scan(&item.ID, &statement, &item.Origin, &raw, &item.SourceHash); err != nil {
			return nil, err
		}
		if len(raw) > 2048 || json.Unmarshal([]byte(raw), &item.Proposal) != nil {
			continue
		}
		expected, err := auxiliaryStatement(item.Proposal)
		if err != nil || expected != statement || statement == goal || item.Origin == goal {
			continue
		}
		source, err := auxiliaryProofSource(item.Proposal)
		canonical, marshalErr := json.Marshal(item.Proposal)
		if err != nil || marshalErr != nil || sourceDigest(string(canonical)) != item.ID || sourceDigest(source) != item.SourceHash {
			continue
		}
		score := auxiliaryRelevance(goal, statement, item.Proposal.Domain)
		if score > 0 {
			matches = append(matches, ranked{entry: ProofMemoryEntry{Statement: statement, Recipe: item.Proposal.Recipe, Proved: true, Auxiliary: &item}, score: score})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(matches, func(i, j int) bool { return matches[i].score > matches[j].score })
	var out []ProofMemoryEntry
	for _, match := range matches[:min(len(matches), 4)] {
		out = append(out, match.entry)
	}
	return out, nil
}

func rememberedAuxiliary(memory []ProofMemoryEntry) (*AuxiliaryProposal, string) {
	for _, entry := range memory {
		if !entry.Proved || entry.Auxiliary == nil {
			continue
		}
		item := entry.Auxiliary
		source, err := auxiliaryProofSource(item.Proposal)
		raw, marshalErr := json.Marshal(item.Proposal)
		if err != nil || marshalErr != nil || sourceDigest(source) != item.SourceHash || sourceDigest(string(raw)) != item.ID {
			continue
		}
		proposal := item.Proposal
		return &proposal, item.ID
	}
	return nil, ""
}
