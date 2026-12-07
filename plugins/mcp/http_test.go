package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/liangyt123/stepharbor/src/service/wire"
)

type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

type rejectCaller struct{}

func (rejectCaller) Call(context.Context, wire.Request) (wire.Response, error) {
	panic("unauthorized request reached service")
}

func TestRemoteHTTPGuards(t *testing.T) {
	server := newServer(rejectCaller{})
	token, internal := strings.Repeat("b", 32), strings.Repeat("a", 32)
	for _, bad := range []string{"", internal, strings.Repeat("!", 32), strings.Repeat("a", 513)} {
		if _, err := remoteHandler(server, bad, internal); err == nil {
			t.Fatal("accepted invalid credential")
		}
	}
	if err := serveHTTP(context.Background(), server, "0.0.0.0:8790", token, internal); err == nil {
		t.Fatal("non-loopback listen accepted")
	}
	h, err := remoteHandler(server, token, internal)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, path, auth, host, origin string
		duplicate                      bool
		want                           int
	}{
		{"missing", "/mcp", "", "127.0.0.1:8790", "", false, 401},
		{"wrong", "/mcp", "Bearer " + internal, "127.0.0.1:8790", "", false, 401},
		{"ambiguous", "/mcp", "Bearer " + token, "127.0.0.1:8790", "", true, 401},
		{"origin", "/mcp", "Bearer " + token, "127.0.0.1:8790", "https://example.invalid", false, 403},
		{"host", "/mcp", "Bearer " + token, "example.invalid", "", false, 403},
		{"path", "/v1/call", "Bearer " + token, "127.0.0.1:8790", "", false, 404},
		{"query", "/mcp?token=x", "Bearer " + token, "127.0.0.1:8790", "", false, 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "http://127.0.0.1:8790"+tc.path, strings.NewReader("{}"))
			req.Host = tc.host
			if tc.auth != "" {
				req.Header.Set("Authorization", tc.auth)
			}
			if tc.duplicate {
				req.Header.Add("Authorization", tc.auth)
			}
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want || rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("got %d want %d", rec.Code, tc.want)
			}
			if tc.want == 401 && rec.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Fatal("missing auth challenge")
			}
		})
	}
	req := httptest.NewRequest("POST", "http://127.0.0.1:8790/mcp", strings.NewReader(strings.Repeat("x", wire.MaxRequest+4097)))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized request got %d: %s", rec.Code, rec.Body.String())
	}
}
