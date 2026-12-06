package ollama

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestGenerateJSON(t *testing.T) {
	for _, tc := range []struct {
		name     string
		response string
		ok       bool
	}{
		{"valid", "{\"Value\":7}", true},
		{"unknown", "{\"Value\":7,\"Extra\":1}", false},
		{"trailing", "{\"Value\":7} {}", false},
		{"invalid", "not JSON", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var input map[string]any
				if err := json.NewDecoder(r.Body).Decode(&input); err != nil || r.URL.Path != "/api/generate" || input["stream"] != false || input["format"] != "json" {
					t.Errorf("unexpected request: %s %+v %v", r.URL.Path, input, err)
				}
				_ = json.NewEncoder(w).Encode(map[string]string{"response": tc.response})
			}))
			defer server.Close()
			input := map[string]any{"model": "fixture", "stream": true}
			out, err := GenerateJSON[struct{ Value int }](context.Background(), Config{Endpoint: server.URL + "/api/generate", Timeout: time.Second}, input)
			if (err == nil) != tc.ok || (tc.ok && out.Value != 7) || input["stream"] != true {
				t.Fatalf("result=%+v err=%v", out, err)
			}
		})
	}
}

func TestGenerateJSONBoundAndNoRedirect(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("unexpected redirect")
	}))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"response": "{\"Value\":7}"})
	}))
	defer server.Close()
	for _, path := range []string{"/redirect", "/oversize"} {
		if _, err := GenerateJSON[struct{ Value int }](context.Background(), Config{Endpoint: server.URL + path, Timeout: time.Second, MaxResponseBytes: 8}, nil); err == nil {
			t.Fatalf("accepted %s", path)
		}
	}
}
