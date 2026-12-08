package retrieval

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/liangyt123/stepharbor/src/httpkit"
)

func TestVectorStoreAndEmbedding(t *testing.T) {
	var created, upserted bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/collections/example":
			if r.Method == "GET" && !created {
				w.WriteHeader(404)
				return
			}
			if r.Method == "PUT" {
				created = true
			}
			w.Write([]byte(`{}`))
		case "/api/embed":
			w.Write([]byte(`{"embeddings":[[1,2]]}`))
		case "/collections/example/points/search":
			w.Write([]byte(`{"result":[{"payload":"example"}]}`))
		case "/collections/example/points":
			var request struct{ Points []VectorPoint[string] }
			if r.Method != "PUT" || r.URL.Query().Get("wait") != "true" || json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Points) != 1 || request.Points[0].Payload != "example" {
				t.Errorf("invalid upsert %s %s", r.Method, r.URL)
			}
			upserted = true
			w.Write([]byte(`{}`))
		default:
			t.Errorf("unexpected endpoint %s", r.URL)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	client, err := httpkit.NewJSONClient(httpkit.JSONConfig{BaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx := context.Background()
	store := VectorStore[string]{Client: client, Collection: "example", Dimension: 2}
	if err = store.Ensure(ctx); err != nil || !created {
		t.Fatalf("ensure %v", err)
	}
	vectors, err := EmbedOllama(ctx, client, "installed", []string{"query"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := store.Search(ctx, vectors[0], 1)
	if err != nil || len(rows) != 1 || rows[0] != "example" {
		t.Fatalf("search %v %v", rows, err)
	}
	if err = store.Upsert(ctx, []VectorPoint[string]{{ID: "id", Vector: vectors[0], Payload: rows[0]}}); err != nil || !upserted {
		t.Fatalf("upsert %v", err)
	}
	if _, err = EmbedOllama(ctx, client, "installed", []string{"query"}, 3); err == nil {
		t.Fatal("wrong dimension accepted")
	}
	if _, err = store.Search(ctx, []float32{1}, 1); err == nil {
		t.Fatal("wrong query dimension accepted")
	}
}
