package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func TestActivityHTTP(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	path := filepath.Join(t.TempDir(), "activity.db")
	s, err := openActivity(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	server := httptest.NewServer(s.routes())
	defer server.Close()
	call := func(method, route string, body any, want int, out any) {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(ctx, method, server.URL+route, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("%s %s: status=%d want=%d", method, route, resp.StatusCode, want)
		}
		if out != nil {
			if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
	}
	route := "/activities/launch-week/progress"
	p := progress{ID: "first", Participant: "lin", CompletedActions: 3}
	call("POST", route, p, 202, nil)
	call("POST", route, p, 202, nil)
	conflict := p
	conflict.CompletedActions++
	call("POST", route, conflict, 409, nil)
	p.ID = "second"
	call("POST", route, p, 202, nil)
	call("POST", route, progress{ID: "sam", Participant: "sam", CompletedActions: 1}, 202, nil)
	for _, id := range []string{"first", "second", "sam"} {
		for {
			req, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/progress/"+id, nil)
			if err != nil {
				t.Fatal(err)
			}
			res, err := server.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			status := res.StatusCode
			var result map[string]string
			err = json.NewDecoder(res.Body).Decode(&result)
			res.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			if status == 200 {
				want := "goal met"
				if id == "sam" {
					want = "goal not met"
				}
				if result["result"] != want {
					t.Fatal(result)
				}
				break
			}
			if status != 202 {
				t.Fatal(status)
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	for user, want := range map[string]int{"lin": 100, "sam": 0} {
		var result map[string]int
		call("GET", "/activities/launch-week/participants/"+user+"/points", nil, 200, &result)
		if result["points"] != want {
			t.Fatal(result)
		}
	}
}
