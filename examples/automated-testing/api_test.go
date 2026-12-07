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

func TestTestingHTTP(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	s, err := openTesting(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	server := httptest.NewServer(s.routes())
	defer server.Close()
	call := func(method, path string, input any, out any) int {
		t.Helper()
		raw, err := json.Marshal(input)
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
	var suites []string
	if code := call("GET", "/suites", nil, &suites); code != 200 || len(suites) != 4 {
		t.Fatalf("suites=%v status=%d", suites, code)
	}
	for _, suite := range suites {
		req := runRequest{ID: suite, Suite: suite, Revision: "commit-001"}
		if code := call("POST", "/runs", req, nil); code != 202 {
			t.Fatal(code)
		}
		if code := call("POST", "/runs", req, nil); code != 202 {
			t.Fatal(code)
		}
		req.Revision = "other"
		if code := call("POST", "/runs", req, nil); code != 409 {
			t.Fatal(code)
		}
		var result struct {
			Approved bool
			Report   search.State[Pipeline, MatrixCase]
		}
		for {
			code := call("GET", "/runs/"+suite, nil, &result)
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
		want := suite == "standard" || suite == "transient"
		if result.Approved != want || result.Report.Data.Revision != "commit-001" {
			t.Fatalf("suite=%s result=%+v", suite, result)
		}
		if want {
			attempts := 14
			if suite == "transient" {
				attempts = 15
			}
			if result.Report.Issued != attempts {
				t.Fatal(result.Report.Issued)
			}
		} else {
			for _, row := range result.Report.Data.History {
				if row.Stage != "unit" {
					t.Fatal("downstream stage ran", row)
				}
			}
		}
	}
}
