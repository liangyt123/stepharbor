package main

import (
	"context"
	"strings"

	"github.com/liangyt123/stepharbor/plugins/knowledge"
	knowledgesqlite "github.com/liangyt123/stepharbor/plugins/knowledge/sqlite"
)

// Hints are advisory; every selected recipe is checked again.
type Hint struct {
	Statement, Path string
	Proved          bool
	Auxiliary       *Equality
}

const catalog = "math-temp-recipes-v2"

func loadHints(ctx context.Context, path, identity string, g *goal) ([]Hint, error) {
	store, err := knowledgesqlite.Open(ctx, path)
	if err != nil {
		return nil, err
	}
	defer store.Close()
	var out []Hint
	err = store.View(ctx, func(tx knowledge.Tx) error {
		for _, leaf := range g.leaves() {
			rows, err := knowledge.List[Hint](ctx, tx, catalog, identity, []string{leaf.Statement}, 8)
			if err != nil {
				return err
			}
			for _, row := range rows {
				if row.Value.Statement == leaf.Statement && initialPath(row.Value.Path) {
					out = append(out, row.Value)
				}
			}
		}
		if g.Left == nil {
			var domains []string
			if strings.Contains(g.Statement, "ℕ") || strings.Contains(g.Statement, "Nat") {
				domains = append(domains, "Nat")
			}
			if strings.Contains(g.Statement, "ℤ") || strings.Contains(g.Statement, "Int") {
				domains = append(domains, "Int")
			}
			if len(domains) > 0 {
				rows, err := knowledge.List[Hint](ctx, tx, catalog+"-aux", identity, domains, 4)
				if err != nil {
					return err
				}
				for _, row := range rows {
					h := row.Value
					if h.Auxiliary != nil && h.Proved {
						if stmt, _, err := inspectEquality(*h.Auxiliary); err == nil && stmt != g.Statement && stmt == h.Statement && initialPath(h.Auxiliary.Path) {
							out = append(out, h)
						}
					}
				}
			}
		}
		return nil
	})
	return out, err
}
func saveHints(ctx context.Context, path, identity string, s State) error {
	store, err := knowledgesqlite.Open(ctx, path)
	if err != nil {
		return err
	}
	defer store.Close()
	return store.Update(ctx, func(tx knowledge.Tx) error {
		for _, f := range s.Findings {
			c, r := f.Candidate, f.Receipt
			if c.Auxiliary != nil && r.Auxiliary != nil {
				lemma, err := auxiliaryCandidate(c)
				if err == nil {
					c, r = lemma, *r.Auxiliary
				}
			}
			if c.Equality != nil && r.Status == "proved" {
				expected, err := source(c)
				if err == nil && r.Source == expected && r.SourceSHA256 == digest(expected) {
					h := Hint{Statement: c.Statement, Path: c.Path, Proved: true, Auxiliary: c.Equality}
					if err := knowledge.Insert(ctx, tx, catalog+"-aux", identity, knowledge.Record[Hint]{Group: c.Equality.Domain, ID: digest(equalityKey(*c.Equality) + c.Path), Priority: 1, Value: h}); err != nil {
						return err
					}
				}
			}
			if !initialPath(c.Path) || (r.Status != "proved" && r.Status != "unproved") {
				continue
			}
			expected, err := source(c)
			if err != nil || r.Source != expected || r.SourceSHA256 != digest(expected) {
				continue
			}
			priority := 0
			if r.Status == "proved" {
				priority = 1
			}
			h := Hint{Statement: c.Statement, Path: c.Path, Proved: r.Status == "proved"}
			if err := knowledge.Insert(ctx, tx, catalog, identity, knowledge.Record[Hint]{Group: c.Statement, ID: digest(c.Path + ":" + r.Status), Priority: priority, Value: h}); err != nil {
				return err
			}
		}
		return nil
	})
}
