package executor

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHTTPProtocolBounds(t *testing.T) {
	ctx := context.Background()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test" {
			t.Error("missing authentication")
		}
		id := strings.TrimPrefix(r.URL.Path, "/executions/")
		switch id {
		case "missing":
			w.WriteHeader(http.StatusNotFound)
		case "conflict":
			w.WriteHeader(http.StatusConflict)
		case "large":
			w.Write([]byte(strings.Repeat("x", 2048)))
		case "mismatch":
			json.NewEncoder(w).Encode(Status{ID: "other", State: Running})
		case "redirect":
			http.Redirect(w, r, "/other", http.StatusFound)
		default:
			if r.Method == http.MethodPut {
				var spec Spec
				if err := json.NewDecoder(r.Body).Decode(&spec); err != nil || spec.ID != id {
					t.Error("invalid spec")
				}
			}
			json.NewEncoder(w).Encode(Status{ID: id, State: Running})
		}
	}))
	defer server.Close()
	e, err := NewHTTP(server.URL, "test", time.Second, 1024)
	if err != nil {
		t.Fatal(err)
	}
	spec := Spec{ID: "test", Kind: "experiment", Deadline: time.Now().Add(time.Minute)}
	if s, err := e.Submit(ctx, spec); err != nil || s.State != Running {
		t.Fatal(s, err)
	}
	for id, want := range map[string]error{"missing": ErrMissing, "conflict": ErrConflict, "large": ErrInvalid, "mismatch": ErrInvalid, "../bad": ErrInvalid} {
		if _, err := e.Inspect(ctx, id); !errors.Is(err, want) {
			t.Fatalf("%s: %v", id, err)
		}
	}
	if _, err := e.Inspect(ctx, "redirect"); err == nil {
		t.Fatal("followed redirect")
	}
	if _, err := NewHTTP("http://example.com", "", time.Second, 1024); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := e.Inspect(cancelled, "test"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
