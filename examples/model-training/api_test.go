package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestTrainingHTTP(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s, err := openTraining(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	server := httptest.NewServer(s.routes())
	defer server.Close()
	call := func(method, path string, data, out any) int {
		t.Helper()
		raw, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(ctx, method, server.URL+path, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if out != nil && res.StatusCode == 200 {
			if err := json.NewDecoder(res.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
		return res.StatusCode
	}
	var models []modelConfig
	if code := call("GET", "/models", nil, &models); code != 200 || len(models) != 4 {
		t.Fatalf("models=%v code=%d", models, code)
	}
	for _, model := range models {
		data := map[string]string{"id": "run-" + model.ID, "modelId": model.ID}
		if code := call("POST", "/runs", data, nil); code != 202 {
			t.Fatal(code)
		}
		if code := call("POST", "/runs", data, nil); code != 202 {
			t.Fatal(code)
		}
	}
	if code := call("POST", "/runs", map[string]string{"id": "run-a", "modelId": "b"}, nil); code != 409 {
		t.Fatal(code)
	}
	best, loss := "", 100
	for _, model := range models {
		var result struct {
			Result trainingState
		}
		for {
			code := call("GET", "/runs/run-"+model.ID, nil, &result)
			if code == 200 {
				break
			}
			if code != 202 {
				t.Fatal(code)
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(10 * time.Millisecond):
			}
		}
		if result.Result.Status != "completed" || result.Result.Result.ID != model.ID {
			t.Fatal(result)
		}
		if result.Result.Result.Loss < loss {
			best, loss = model.ID, result.Result.Result.Loss
		}
	}
	if best != "c" || loss != 0 {
		t.Fatal(best, loss)
	}
}
