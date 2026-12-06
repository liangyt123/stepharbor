package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"stepharbor/plugins/knowledge"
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
	item := RememberedAuxiliary{ID: sourceDigest(string(raw)), Origin: origin, Proposal: receipt.Proposal, SourceHash: receipt.Proof.SourceSHA256}
	return putAuxiliaryMemory(ctx, tx, identity, statement, item)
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

func loadAuxiliaryMemory(ctx context.Context, tx *sql.Tx, identity, goal string) ([]ProofMemoryEntry, error) {
	if len(theoremTargets(goal)) != 1 {
		return nil, nil // auxiliary composition currently supports unsplit goals
	}
	var groups []string
	if strings.Contains(goal, "ℕ") || strings.Contains(goal, "Nat") {
		groups = append(groups, "Nat")
	}
	if strings.Contains(goal, "ℤ") || strings.Contains(goal, "Int") {
		groups = append(groups, "Int")
	}
	if len(groups) == 0 {
		return nil, nil
	}
	records, err := knowledge.List[ProofMemoryEntry](ctx, tx, auxiliaryCatalog, identity, groups, 128)
	if err != nil {
		return nil, err
	}
	type ranked struct {
		entry ProofMemoryEntry
		score int
	}
	var matches []ranked
	for _, record := range records {
		entry := record.Value
		if entry.Auxiliary == nil || !entry.Proved || record.ID != entry.Auxiliary.ID || record.Group != entry.Auxiliary.Proposal.Domain {
			continue
		}
		item, statement := *entry.Auxiliary, entry.Statement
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
	sort.SliceStable(matches, func(i, j int) bool { return matches[i].score > matches[j].score })
	var out []ProofMemoryEntry
	for _, match := range matches[:min(len(matches), 4)] {
		out = append(out, match.entry)
	}
	return out, nil
}

func putAuxiliaryMemory(ctx context.Context, tx *sql.Tx, identity, statement string, item RememberedAuxiliary) error {
	return knowledge.Insert(ctx, tx, auxiliaryCatalog, identity, knowledge.Record[ProofMemoryEntry]{
		Group: item.Proposal.Domain, ID: item.ID,
		Value: ProofMemoryEntry{Statement: statement, Recipe: item.Proposal.Recipe, Proved: true, Auxiliary: &item},
	})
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
