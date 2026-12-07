package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestChatCompatibleOutput(t *testing.T) {
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		var b struct {
			Model          string
			Messages       []struct{ Content string }
			ResponseFormat map[string]string `json:"response_format"`
		}
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer fixture" || b.Model != "fixture" || b.ResponseFormat["type"] != "json_object" || len(b.Messages) != 1 || !strings.Contains(b.Messages[0].Content, "schema") {
			t.Errorf("bad request %+v %v", b, err)
		}
		out := "{\"Value\":7}"
		if n == 1 {
			out = "{\"Unexpected\":1}"
		} else if !strings.Contains(b.Messages[0].Content, "previous response") {
			t.Error("missing correction")
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": out}, "finish_reason": "stop"}}})
	}))
	defer s.Close()
	v, err := ChatJSON[struct{ Value int }](context.Background(), ChatConfig{OutputConfig: OutputConfig{Timeout: time.Second, Structured: true, Retries: 1}, Endpoint: s.URL + "/v1/chat/completions", Model: "fixture", APIKey: "fixture"}, "test")
	if err != nil || v.Value != 7 || calls.Load() != 2 {
		t.Fatalf("%+v %v calls=%d", v, err, calls.Load())
	}
	for _, url := range []string{"http://example.com/v1/chat/completions", "https://user:pass@example.com/api", "https://example.com/api?key=x"} {
		if (ChatConfig{Endpoint: url, Model: "fixture", APIKey: "fixture"}).Validate() == nil {
			t.Fatalf("accepted %s", url)
		}
	}
}
