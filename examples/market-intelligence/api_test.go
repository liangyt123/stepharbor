package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/search"
)

func TestServiceHTTP(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	handler, closeService, err := openService(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer closeService()
	server := httptest.NewServer(handler)
	defer server.Close()
	body, err := json.Marshal(map[string]any{"id": "first"})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		req, err := http.NewRequestWithContext(ctx, "POST", server.URL+"/analyses", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 202 {
			t.Fatal(res.StatusCode)
		}
	}
	var result struct {
		Result search.State[Report, Hypothesis]
	}
	for {
		req, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/analyses/first", nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		code := res.StatusCode
		if code == 200 {
			err = json.NewDecoder(res.Body).Decode(&result)
		}
		res.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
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
	if result.Result.Status != search.Converged || result.Result.Round != 3 || result.Result.Issued != 9 || result.Result.Data.Failed != 0 || len(result.Result.Data.Assessments) != 3 {
		t.Fatal(result)
	}
}
