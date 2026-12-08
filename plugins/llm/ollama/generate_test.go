package ollama

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/plugins/llm"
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

func TestStructuredCorrection(t *testing.T) {
	type experiment struct {
		X int `json:"x" schema:"required"`
	}
	type reply struct {
		Text        string `schema:"required"`
		Experiments []experiment
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Format map[string]any
			Prompt string
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
			return
		}
		if input.Format["additionalProperties"] != false || !strings.Contains(input.Prompt, "schema") {
			t.Errorf("missing schema: %+v", input)
		}
		responses := []string{`{"task":"plan","Text":"valid"}`, `{"Text":""}`, `{"Text":"valid","Experiments":[{"x":3}]}`}
		i := int(calls.Add(1)) - 1
		if i >= len(responses) {
			t.Error("unexpected extra call")
			return
		}
		if i > 0 && !strings.Contains(input.Prompt, "previous response") {
			t.Error("missing correction prompt")
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"response": responses[i]})
	}))
	defer server.Close()
	out, err := GenerateJSON[reply](context.Background(), Config{Endpoint: server.URL, Timeout: time.Second, Structured: true, Retries: 2}, map[string]any{"prompt": "plan"}, func(v reply) error {
		if v.Text == "" {
			return fmt.Errorf("empty text")
		}
		return nil
	})
	if err != nil || out.Text != "valid" || len(out.Experiments) != 1 || out.Experiments[0].X != 3 || calls.Load() != 3 {
		t.Fatalf("out=%+v calls=%d err=%v", out, calls.Load(), err)
	}
}

func TestOutputSchema(t *testing.T) {
	type item struct {
		X    int    `json:"x" schema:"required"`
		Skip string `json:"-"`
	}
	type result struct {
		Items []item
		Next  *item
	}
	s, err := llm.Schema[result]()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(s)
	if err != nil || !strings.Contains(string(raw), `"required":["x"]`) || strings.Contains(string(raw), "Skip") || !strings.Contains(string(raw), `"additionalProperties":false`) {
		t.Fatalf("schema=%s err=%v", raw, err)
	}
	type recursive struct{ Next *recursive }
	if _, err := llm.Schema[recursive](); err == nil {
		t.Fatal("accepted recursive schema")
	}
}
