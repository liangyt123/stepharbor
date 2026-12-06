package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const memoryQuery = "integer polynomial coefficient equality comparison normalization"
const memoryModel = "nomic-embed-text"
const memoryCollection = "/collections/math_discovery_nomic_v1"

type researchMemory struct {
	ollama string
	qdrant string
}

func localResearchMemory() researchMemory {
	return researchMemory{ollama: ollamaURL(), qdrant: serviceURL("MATH_DISCOVERY_QDRANT_URL", "http://127.0.0.1:6333")}
}

// checkedMemoryEvidence reconstructs evidence rather than trusting stored
// verdicts, mismatch fields or free-form text.
func checkedMemoryEvidence(e EvidenceRecord) (EvidenceRecord, bool) {
	if e.Candidate == nil {
		return EvidenceRecord{}, false
	}
	c := *e.Candidate
	equal, valid := verify(c)
	if !valid || e.Key != candidateKey(c) {
		return EvidenceRecord{}, false
	}
	checked := recordEvidence(0, e.Key, c, equal)
	return checked, checked.Status == e.Status
}

func memoryText(e EvidenceRecord) string {
	return fmt.Sprintf("Integer polynomial coefficient comparison: Left=%v Right=%v status=%s", e.Candidate.Left, e.Candidate.Right, e.Status)
}

func sharedFeedback(rows []EvidenceRecord) string {
	var out strings.Builder
	for _, row := range rows[:min(8, len(rows))] {
		if checked, ok := checkedMemoryEvidence(row); ok {
			fmt.Fprintf(&out, "\nPreviously checked example (not a new result): %s.", memoryText(checked))
		}
	}
	return out.String()
}

func memoryPointID(key string) string {
	h := fmt.Sprintf("%x", sha256.Sum256([]byte(key)))
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

func memoryRequest(ctx context.Context, method, endpoint string, body, result any) (int, error) {
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		if err != nil {
			return 0, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(raw))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return res.StatusCode, fmt.Errorf("memory service status %d", res.StatusCode)
	}
	if result != nil {
		err = json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(result)
	}
	return res.StatusCode, err
}

func (m researchMemory) embed(ctx context.Context, input []string) ([][]float32, error) {
	var result struct{ Embeddings [][]float32 }
	_, err := memoryRequest(ctx, http.MethodPost, m.ollama+"/api/embed", map[string]any{
		"model": memoryModel, "input": input, "keep_alive": 0, "truncate": false,
	}, &result)
	if err != nil {
		return nil, err
	}
	if len(result.Embeddings) != len(input) {
		return nil, fmt.Errorf("embedding count mismatch")
	}
	for _, vector := range result.Embeddings {
		if len(vector) != 768 {
			return nil, fmt.Errorf("unexpected embedding dimension %d", len(vector))
		}
	}
	return result.Embeddings, nil
}

func (m researchMemory) ensureCollection(ctx context.Context) error {
	url := m.qdrant + memoryCollection
	status, err := memoryRequest(ctx, http.MethodGet, url, nil, nil)
	if err == nil || status != http.StatusNotFound {
		return err
	}
	_, err = memoryRequest(ctx, http.MethodPut, url, map[string]any{
		"vectors": map[string]any{"size": 768, "distance": "Cosine"},
	}, nil)
	if err != nil {
		// Another process may have created the collection concurrently.
		if _, getErr := memoryRequest(ctx, http.MethodGet, url, nil, nil); getErr == nil {
			return nil
		}
	}
	return err
}

func (m researchMemory) retrieve(ctx context.Context) ([]EvidenceRecord, error) {
	if err := m.ensureCollection(ctx); err != nil {
		return nil, err
	}
	vectors, err := m.embed(ctx, []string{"search_query: " + memoryQuery})
	if err != nil {
		return nil, err
	}
	var result struct {
		Result []struct{ Payload EvidenceRecord }
	}
	_, err = memoryRequest(ctx, http.MethodPost, m.qdrant+memoryCollection+"/points/search", map[string]any{
		"vector": vectors[0], "limit": 8, "with_payload": true,
	}, &result)
	if err != nil {
		return nil, err
	}
	var out []EvidenceRecord
	seen := map[string]bool{}
	for _, row := range result.Result[:min(8, len(result.Result))] {
		if checked, ok := checkedMemoryEvidence(row.Payload); ok && !seen[checked.Key] {
			out = append(out, checked)
			seen[checked.Key] = true
		}
	}
	return out, nil
}

func (m researchMemory) publish(ctx context.Context, rows []EvidenceRecord) (int, error) {
	var checked []EvidenceRecord
	seen := map[string]bool{}
	for _, row := range rows {
		if e, ok := checkedMemoryEvidence(row); ok && !seen[e.Key] {
			checked = append(checked, e)
			seen[e.Key] = true
		}
	}
	if len(checked) == 0 {
		return 0, nil
	}
	if err := m.ensureCollection(ctx); err != nil {
		return 0, err
	}
	published := 0
	for start := 0; start < len(checked); start += 16 {
		batch := checked[start:min(start+16, len(checked))]
		input := make([]string, len(batch))
		for i, row := range batch {
			input[i] = "search_document: " + memoryText(row)
		}
		vectors, err := m.embed(ctx, input)
		if err != nil {
			return published, err
		}
		points := make([]map[string]any, len(batch))
		for i, row := range batch {
			points[i] = map[string]any{"id": memoryPointID(row.Key), "vector": vectors[i], "payload": row}
		}
		_, err = memoryRequest(ctx, http.MethodPut, m.qdrant+memoryCollection+"/points?wait=true", map[string]any{"points": points}, nil)
		if err != nil {
			return published, err
		}
		published += len(batch)
	}
	return published, nil
}
