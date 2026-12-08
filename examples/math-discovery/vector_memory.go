package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/liangyt123/stepharbor/plugins/retrieval"
	policy "github.com/liangyt123/stepharbor/plugins/search"
	"github.com/liangyt123/stepharbor/src/httpkit"
)

const vectorModel = "nomic-embed-text"
const vectorQuery = "integer polynomial coefficient equality comparison normalization"

// Vector evidence contains only typed, independently recalculable comparisons.
// Retrieved examples are advisory, never added to this run's findings or coverage.
type VectorEvidence struct {
	Polynomial Polynomial
	Key        string
	Equal      bool
}

func vectorEvidence(p Polynomial) (VectorEvidence, bool) {
	result, err := inspectPolynomial(p)
	if err != nil {
		return VectorEvidence{}, false
	}
	return VectorEvidence{p, polynomialKey(p), result.Equal}, true
}
func verifiedVectorEvidence(e VectorEvidence) bool {
	actual, ok := vectorEvidence(e.Polynomial)
	return ok && e.Key == actual.Key && e.Equal == actual.Equal
}
func vectorText(e VectorEvidence) string {
	return fmt.Sprintf("Integer polynomial Left=%v Right=%v Equal=%t", e.Polynomial.Left, e.Polynomial.Right, e.Equal)
}
func vectorFeedback(rows []VectorEvidence) string {
	var b strings.Builder
	for _, e := range rows[:min(8, len(rows))] {
		if verifiedVectorEvidence(e) {
			fmt.Fprintf(&b, "\nPreviously checked example (not a new result): %s", vectorText(e))
		}
	}
	return b.String()
}
func vectorPointID(key string) string {
	h := digest(key)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}
func vectorClients(c Config) (*httpkit.JSONClient, *httpkit.JSONClient, error) {
	base, ok := strings.CutSuffix(strings.TrimRight(c.Endpoint, "/"), "/api/generate")
	if !ok {
		return nil, nil, fmt.Errorf("vector memory requires an Ollama /api/generate endpoint")
	}
	open := func(url string) (*httpkit.JSONClient, error) {
		return httpkit.NewJSONClient(httpkit.JSONConfig{BaseURL: url, Timeout: 45 * time.Second, MaxResponseBytes: 8 << 20, Client: &http.Client{Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}})
	}
	embed, err := open(base)
	if err != nil {
		return nil, nil, err
	}
	store, err := open(c.VectorURL)
	if err != nil {
		embed.Close()
		return nil, nil, err
	}
	return embed, store, nil
}

// Exchange typed, locally checked records using one bounded vector transport.
// Domain callers supply admission, stable identity and embedding text.
func exchangeMemory[T any](ctx context.Context, c Config, collection, query string, rows []T, publish bool, key func(T) string, valid func(T) bool, describe func(T) string) ([]T, error) {
	embed, client, err := vectorClients(c)
	if err != nil {
		return nil, err
	}
	defer embed.Close()
	defer client.Close()
	store := retrieval.VectorStore[T]{Client: client, Collection: collection, Dimension: 768}
	if err = store.Ensure(ctx); err != nil {
		return nil, err
	}
	if !publish {
		progress(c, "embedding query and retrieving Qdrant memory collection=%s", collection)
		vectors, err := resourceCall(ctx, "gpu", func() ([][]float32, error) {
			return retrieval.EmbedOllama(ctx, embed, vectorModel, []string{"search_query: " + query}, 768)
		})
		if err != nil {
			return nil, err
		}
		rows, err = store.Search(ctx, vectors[0], 8)
		if err != nil {
			return nil, err
		}
	}
	seen := policy.Keys[string]{}
	var checked []T
	for _, row := range rows {
		if valid(row) && seen.Admit(key(row)) {
			checked = append(checked, row)
		}
	}
	progress(c, "Qdrant memory collection=%s accepted=%d publish=%t", collection, len(checked), publish)
	if !publish {
		return checked, nil
	}
	for start := 0; start < len(checked); start += 16 {
		batch := checked[start:min(start+16, len(checked))]
		texts := make([]string, len(batch))
		for i, e := range batch {
			texts[i] = "search_document: " + describe(e)
		}
		vectors, err := resourceCall(ctx, "gpu", func() ([][]float32, error) { return retrieval.EmbedOllama(ctx, embed, vectorModel, texts, 768) })
		if err != nil {
			return nil, err
		}
		points := make([]retrieval.VectorPoint[T], len(batch))
		for i, e := range batch {
			points[i] = retrieval.VectorPoint[T]{ID: vectorPointID(key(e)), Vector: vectors[i], Payload: e}
		}
		if err = store.Upsert(ctx, points); err != nil {
			return nil, err
		}
	}
	return checked, nil
}

func vectorMemory(ctx context.Context, c Config, findings []Finding, publish bool) ([]VectorEvidence, error) {
	var rows []VectorEvidence
	for _, f := range findings {
		if p := f.Candidate.Polynomial; p != nil && f.Receipt.Polynomial != nil {
			e, ok := vectorEvidence(*p)
			if ok && e.Equal == f.Receipt.Polynomial.Equal {
				rows = append(rows, e)
			}
		}
	}
	return exchangeMemory(ctx, c, "math_discovery_temp_nomic_v1", vectorQuery, rows, publish, func(e VectorEvidence) string { return e.Key }, verifiedVectorEvidence, vectorText)
}

// Arithmetic memory never treats lack of a finite witness as a proof.
type ArithmeticMemory struct {
	Equality Equality
	Key      string
	Witness  *Witness
}

func arithmeticMemoryRow(e Equality) (ArithmeticMemory, bool) {
	_, witness, err := inspectEquality(e)
	if err != nil || !initialPath(e.Path) {
		return ArithmeticMemory{}, false
	}
	return ArithmeticMemory{Equality: e, Key: equalityKey(e), Witness: witness}, true
}

func validArithmeticMemory(e ArithmeticMemory) bool {
	actual, ok := arithmeticMemoryRow(e.Equality)
	if !ok || actual.Key != e.Key || (actual.Witness == nil) != (e.Witness == nil) {
		return false
	}
	return actual.Witness == nil || *actual.Witness == *e.Witness
}

func arithmeticMemoryText(e ArithmeticMemory) string {
	statement, _, _ := inspectEquality(e.Equality)
	if e.Witness != nil {
		return fmt.Sprintf("%s; counterexample x=%d y=%d left=%s right=%s", statement, e.Witness.X, e.Witness.Y, e.Witness.Left, e.Witness.Right)
	}
	return statement + "; no counterexample in bounded sample (not a proof)"
}

func arithmeticFeedback(rows []ArithmeticMemory) string {
	var b strings.Builder
	for _, row := range rows[:min(8, len(rows))] {
		if validArithmeticMemory(row) {
			fmt.Fprintf(&b, "\nPreviously checked example (advisory, not a new result): %s", arithmeticMemoryText(row))
		}
	}
	return b.String()
}

func arithmeticMemory(ctx context.Context, c Config, findings []Finding, publish bool) ([]ArithmeticMemory, error) {
	var rows []ArithmeticMemory
	for _, f := range findings {
		if e := f.Candidate.Equality; e != nil {
			if row, ok := arithmeticMemoryRow(*e); ok {
				rows = append(rows, row)
			}
		}
	}
	return exchangeMemory(ctx, c, "math_discovery_arithmetic_v1", c.Topic, rows, publish, func(e ArithmeticMemory) string { return e.Key }, validArithmeticMemory, arithmeticMemoryText)
}
