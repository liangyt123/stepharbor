package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestResearchMemoryRoundTrip(t *testing.T) {
	var mu sync.Mutex
	var stored []EvidenceRecord
	var ids []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/api/embed":
			var input struct{ Input []string }
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				http.Error(w, "invalid", 400)
				return
			}
			vectors := make([][]float32, len(input.Input))
			for i := range vectors {
				vectors[i] = make([]float32, 768)
				vectors[i][0] = 1
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": vectors})
		case memoryCollection:
			w.WriteHeader(http.StatusOK)
		case memoryCollection + "/points":
			var body struct {
				Points []struct {
					ID      string
					Payload EvidenceRecord
				}
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || r.URL.Query().Get("wait") != "true" {
				http.Error(w, "invalid", 400)
				return
			}
			stored, ids = nil, nil
			for _, p := range body.Points {
				stored = append(stored, p.Payload)
				ids = append(ids, p.ID)
			}
			w.WriteHeader(http.StatusOK)
		case memoryCollection + "/points/search":
			var result []map[string]any
			for _, row := range stored {
				result = append(result, map[string]any{"payload": row})
			}
			if len(stored) > 0 {
				tampered := stored[0]
				tampered.Status = "rejected"
				result = append(result, map[string]any{"payload": tampered})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"result": result})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	snapshotIDs := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), ids...)
	}
	m := researchMemory{ollama: server.URL, qdrant: server.URL}
	c := Candidate{[]int64{1, 2}, []int64{1, 2, 0}}
	e := recordEvidence(1, candidateKey(c), c, true)
	rows := []EvidenceRecord{e, e, {Status: "invalid"}}
	n, err := m.publish(context.Background(), rows)
	if err != nil || n != 1 || len(snapshotIDs()) != 1 {
		t.Fatalf("published=%d err=%v", n, err)
	}
	first := snapshotIDs()
	n, err = m.publish(context.Background(), rows)
	if err != nil || n != 1 || !reflect.DeepEqual(first, snapshotIDs()) {
		t.Fatalf("unstable point identity: %v err=%v", snapshotIDs(), err)
	}
	got, err := m.retrieve(context.Background())
	if err != nil || len(got) != 1 || got[0].Key != e.Key || got[0].Round != 0 {
		t.Fatalf("retrieved=%+v err=%v", got, err)
	}
	if !strings.Contains(sharedFeedback(got), "Previously checked example") {
		t.Fatal("missing validated feedback")
	}
}

func TestMemoryRejectsFabricatedEvidence(t *testing.T) {
	c := Candidate{[]int64{1}, []int64{2}}
	e := recordEvidence(1, candidateKey(c), c, false)
	e.Status = "accepted"
	if _, ok := checkedMemoryEvidence(e); ok || sharedFeedback([]EvidenceRecord{e}) != "" {
		t.Fatal("accepted false equality")
	}
}
