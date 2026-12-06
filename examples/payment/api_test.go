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

func TestPaymentHTTP(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s, err := openPayment(ctx, t.TempDir(), 20*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	server := httptest.NewServer(s.routes())
	defer server.Close()
	call := func(method, route string, input any) (int, map[string]any) {
		t.Helper()
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(ctx, method, server.URL+route, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var body map[string]any
		if res.StatusCode < 400 {
			if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
		}
		return res.StatusCode, body
	}
	require := func(method, route string, input any, want int) {
		t.Helper()
		if got, _ := call(method, route, input); got != want {
			t.Fatalf("%s %s: got %d want %d", method, route, got, want)
		}
	}
	p := paymentRequest{ID: "p1", Amount: 100, Currency: "USD"}
	require("POST", "/payments", p, 202)
	require("POST", "/payments", p, 202)
	p.Amount++
	require("POST", "/payments", p, 409)
	poll := func(method, route string, input any, pending int) map[string]any {
		t.Helper()
		for {
			code, body := call(method, route, input)
			if code == 200 {
				return body
			}
			if code != pending {
				t.Fatalf("%s: unexpected status %d", route, code)
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	poll("POST", "/demo/channel/p1/decision", map[string]string{"status": "paid"}, 404)
	check := func(route, want string) {
		t.Helper()
		body := poll("GET", route, nil, 202)
		result, ok := body["result"].(map[string]any)
		if !ok || result["Status"] != want {
			t.Fatalf("%s: %+v", route, body)
		}
	}
	check("/payments/p1", "paid")
	r := refundRequest{ID: "r1", OrderID: "p1", Amount: 40}
	require("POST", "/refunds", r, 202)
	require("POST", "/refunds", r, 202)
	check("/refunds/r1", "refunded")
	require("POST", "/reconciliations", reconciliationRequest{ID: "c1", OrderID: "p1"}, 202)
	check("/reconciliations/c1", "paid")
	var entries []ledgerEntry
	if err := s.db.Find(&entries).Error; err != nil || len(entries) != 2 {
		t.Fatalf("entries=%+v err=%v", entries, err)
	}
}
