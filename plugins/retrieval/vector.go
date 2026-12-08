package retrieval

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"

	"github.com/liangyt123/stepharbor/src/httpkit"
)

// VectorPoint holds a caller-owned payload and a stable storage identifier.
type VectorPoint[T any] struct {
	ID      string    `json:"id"`
	Vector  []float32 `json:"vector"`
	Payload T         `json:"payload"`
}

// VectorStore is an optional Qdrant adapter. It owns no worker or storage
// lifecycle; the caller supplies the existing bounded JSON transport.
type VectorStore[T any] struct {
	Client     *httpkit.JSONClient
	Collection string
	Dimension  int
}

var collectionName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

func (s VectorStore[T]) path() (string, error) {
	if s.Client == nil || !collectionName.MatchString(s.Collection) || s.Dimension < 1 || s.Dimension > 4096 {
		return "", fmt.Errorf("retrieval: invalid vector store")
	}
	return "/collections/" + s.Collection, nil
}

func validVector(v []float32, dimension int) bool {
	if len(v) != dimension {
		return false
	}
	for _, x := range v {
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return false
		}
	}
	return true
}

// Ensure prepares a cosine collection, tolerating concurrent creation.
func (s VectorStore[T]) Ensure(ctx context.Context) error {
	path, err := s.path()
	if err != nil {
		return err
	}
	get := func() error { return s.Client.CallJSONMethod(ctx, http.MethodGet, path, nil, nil, nil) }
	err = get()
	if err == nil {
		return nil
	}
	var status *httpkit.StatusError
	if !errors.As(err, &status) || status.Status != http.StatusNotFound {
		return err
	}
	err = s.Client.CallJSONMethod(ctx, http.MethodPut, path, nil, map[string]any{"vectors": map[string]any{"size": s.Dimension, "distance": "Cosine"}}, nil)
	if err != nil && get() == nil {
		return nil
	}
	return err
}

func (s VectorStore[T]) Search(ctx context.Context, vector []float32, limit int) ([]T, error) {
	path, err := s.path()
	if err != nil {
		return nil, err
	}
	if !validVector(vector, s.Dimension) || limit < 1 || limit > 100 {
		return nil, fmt.Errorf("retrieval: invalid vector query")
	}
	var response struct{ Result []struct{ Payload T } }
	if err = s.Client.CallJSON(ctx, path+"/points/search", map[string]any{"vector": vector, "limit": limit, "with_payload": true}, &response); err != nil {
		return nil, err
	}
	if len(response.Result) > limit {
		return nil, fmt.Errorf("retrieval: oversized vector result")
	}
	out := make([]T, 0, len(response.Result))
	for _, r := range response.Result {
		out = append(out, r.Payload)
	}
	return out, nil
}

// Upsert waits for durable acknowledgement. Stable caller IDs make retries idempotent.
func (s VectorStore[T]) Upsert(ctx context.Context, points []VectorPoint[T]) error {
	path, err := s.path()
	if err != nil {
		return err
	}
	if len(points) == 0 {
		return nil
	}
	if len(points) > 100 {
		return fmt.Errorf("retrieval: oversized vector batch")
	}
	for _, p := range points {
		if p.ID == "" || !validVector(p.Vector, s.Dimension) {
			return fmt.Errorf("retrieval: invalid vector point")
		}
	}
	return s.Client.CallJSONMethod(ctx, http.MethodPut, path+"/points", url.Values{"wait": {"true"}}, map[string]any{"points": points}, nil)
}

// EmbedOllama calls an already-installed model. It never installs models or
// interprets embeddings as verified evidence.
func EmbedOllama(ctx context.Context, client *httpkit.JSONClient, model string, input []string, dimension int) ([][]float32, error) {
	if client == nil || model == "" || len(input) < 1 || len(input) > 100 || dimension < 1 || dimension > 4096 {
		return nil, fmt.Errorf("retrieval: invalid embedding request")
	}
	var response struct{ Embeddings [][]float32 }
	if err := client.CallJSON(ctx, "/api/embed", map[string]any{"model": model, "input": input, "keep_alive": 0, "truncate": false}, &response); err != nil {
		return nil, err
	}
	if len(response.Embeddings) != len(input) {
		return nil, fmt.Errorf("retrieval: embedding count mismatch")
	}
	for _, v := range response.Embeddings {
		if !validVector(v, dimension) {
			return nil, fmt.Errorf("retrieval: invalid embedding dimension or value")
		}
	}
	return response.Embeddings, nil
}
