package main

import (
	"sort"
	"strings"
)

type Reference struct {
	ID       string
	Keywords string
	Text     string
}

var references = []Reference{
	{"coefficients", "polynomial equality coefficient degree", "Two integer polynomials are equal exactly when every corresponding coefficient is equal."},
	{"zero-padding", "duplicate zero degree normalization", "Appending high-degree zero coefficients leaves a polynomial unchanged."},
	{"symmetry", "duplicate equality symmetry", "Equality is symmetric: reversing the sides gives the same assertion."},
	{"addition", "polynomial addition coefficient", "Polynomial addition is coefficientwise."},
	{"distribution", "polynomial multiplication distribution", "Multiplication distributes over addition in the integer polynomial ring."},
}

// retrieve ranks the small curated corpus by distinct keyword overlap.
func retrieve(query string, limit int) []Reference {
	if limit <= 0 {
		return nil
	}
	words := map[string]bool{}
	for _, word := range strings.Fields(strings.ToLower(query)) {
		words[word] = true
	}
	type hit struct {
		ref   Reference
		score int
	}
	var hits []hit
	for _, ref := range references {
		score := 0
		for _, word := range strings.Fields(ref.Keywords) {
			if words[word] {
				score++
			}
		}
		if score > 0 {
			hits = append(hits, hit{ref, score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	if limit > len(hits) {
		limit = len(hits)
	}
	out := make([]Reference, 0, limit)
	for _, h := range hits[:limit] {
		out = append(out, h.ref)
	}
	return out
}

func referenceContext(s State) string {
	query := "polynomial equality coefficient"
	if s.Duplicates > 0 {
		query += " duplicate normalization"
	}
	if s.Invalid > 0 {
		query += " degree"
	}
	var out strings.Builder
	for _, ref := range retrieve(query, 3) {
		out.WriteString("\nReference ")
		out.WriteString(ref.ID)
		out.WriteString(": ")
		out.WriteString(ref.Text)
	}
	return out.String()
}
