package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"stepharbor/plugins/retrieval"
	policy "stepharbor/plugins/search"
	"stepharbor/src/httpkit"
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
func vectorMemory(ctx context.Context, c Config, findings []Finding, publish bool) ([]VectorEvidence, error) {
	embed, client, err := vectorClients(c)
	if err != nil {
		return nil, err
	}
	defer embed.Close()
	defer client.Close()
	store := retrieval.VectorStore[VectorEvidence]{Client: client, Collection: "math_discovery_temp_nomic_v1", Dimension: 768}
	if err = store.Ensure(ctx); err != nil {
		return nil, err
	}
	seen := policy.Keys[string]{}
	if !publish {
		vectors, err := retrieval.EmbedOllama(ctx, embed, vectorModel, []string{"search_query: " + vectorQuery}, 768)
		if err != nil {
			return nil, err
		}
		rows, err := store.Search(ctx, vectors[0], 8)
		if err != nil {
			return nil, err
		}
		var out []VectorEvidence
		for _, e := range rows {
			if verifiedVectorEvidence(e) && seen.Admit(e.Key) {
				out = append(out, e)
			}
		}
		return out, nil
	}
	var rows []VectorEvidence
	for _, f := range findings {
		if p := f.Candidate.Polynomial; p != nil && f.Receipt.Polynomial != nil {
			e, ok := vectorEvidence(*p)
			if ok && e.Equal == f.Receipt.Polynomial.Equal && seen.Admit(e.Key) {
				rows = append(rows, e)
			}
		}
	}
	for start := 0; start < len(rows); start += 16 {
		batch := rows[start:min(start+16, len(rows))]
		texts := make([]string, len(batch))
		for i, e := range batch {
			texts[i] = "search_document: " + vectorText(e)
		}
		vectors, err := retrieval.EmbedOllama(ctx, embed, vectorModel, texts, 768)
		if err != nil {
			return nil, err
		}
		points := make([]retrieval.VectorPoint[VectorEvidence], len(batch))
		for i, e := range batch {
			points[i] = retrieval.VectorPoint[VectorEvidence]{ID: vectorPointID(e.Key), Vector: vectors[i], Payload: e}
		}
		if err = store.Upsert(ctx, points); err != nil {
			return nil, err
		}
	}
	return rows, nil
}
