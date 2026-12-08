package engine

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/httpkit"
	"github.com/liangyt123/stepharbor/src/operation"
	"github.com/liangyt123/stepharbor/src/scheduler"
)

func TestEngineRunsManagedHTTPOperation(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /double", func(w http.ResponseWriter, r *http.Request) {
		var input int
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			http.Error(w, "invalid input", http.StatusBadRequest)
			return
		}
		switch input {
		case 0:
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusTooManyRequests)
		case 999:
			_, _ = w.Write([]byte(strings.Repeat("x", 128)))
		default:
			_ = json.NewEncoder(w).Encode(input * 2)
		}
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	app := New(Config{Resources: scheduler.ResourceConfig{NetworkSlots: 1}})
	client, err := app.NewJSONClient(httpkit.JSONConfig{BaseURL: server.URL, MaxResponseBytes: 32})
	if err != nil {
		t.Fatal(err)
	}
	op, err := httpkit.JSONOperation[int, int](client, "double", "/double", operation.Policy[int, int](time.Second, nil))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := app.Use(WithManaged("double", op), WithService("verify", func(runCtx context.Context) {
		defer cancel()
		if _, err := op.Execute(runCtx, 0); err == nil {
			t.Error("rate limited request reported success")
		} else {
			var status *httpkit.StatusError
			if !errors.As(err, &status) || status.Permanent() || status.RetryAt.IsZero() {
				t.Errorf("unexpected rate limit error: %v", err)
			}
		}
		if _, err := op.Execute(runCtx, 999); !errors.Is(err, httpkit.ErrResponseTooLarge) {
			t.Errorf("oversized response: %v", err)
		}
		if result, err := op.Execute(runCtx, 7); result != 14 || err != nil {
			t.Errorf("result = %d, err = %v", result, err)
		}
	}, nil)); err != nil {
		t.Fatal(err)
	}
	if err := app.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := op.Execute(context.Background(), 7); !errors.Is(err, operation.ErrClosed) {
		t.Fatalf("managed operation remained open after shutdown: %v", err)
	}
}
