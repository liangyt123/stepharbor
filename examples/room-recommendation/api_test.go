package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestServiceHTTP(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dir := t.TempDir()
	// Opening twice verifies startup seeding does not duplicate rows.
	for range 2 {
		handler, closeService, err := openService(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		func() {
			defer closeService()
			server := httptest.NewServer(handler)
			defer server.Close()
			req, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/recommendations?language=en&topic=go", nil)
			if err != nil {
				t.Fatal(err)
			}
			res, err := server.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if res.StatusCode != 200 {
				t.Fatal(res.StatusCode)
			}
			var got []struct {
				Value struct{ Name string }
				Score float64
			}
			if err := json.NewDecoder(res.Body).Decode(&got); err != nil {
				t.Fatal(err)
			}
			if len(got) != 2 || got[0].Value.Name != "Go Workshop" || got[1].Value.Name != "Go Clinic" {
				t.Fatal(got)
			}
		}()
	}
}
