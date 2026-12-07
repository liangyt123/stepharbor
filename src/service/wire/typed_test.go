package wire

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestTypedCall(t *testing.T) {
	var body atomic.Value
	body.Store(`{"data":{"number":9007199254740993}}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body.Load().(string))) }))
	defer server.Close()
	c, err := NewClient(server.URL, strings.Repeat("x", 32))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	type value struct {
		Number int64 `json:"number"`
	}
	v, fault, err := Call[value](ctx, c, Request{Operation: "list"})
	if err != nil || fault != nil || v.Number != 9007199254740993 {
		t.Fatalf("typed response: %+v %v %v", v, fault, err)
	}
	old, err := c.Call(ctx, Request{Operation: "list"})
	if err != nil || old.Data.(map[string]any)["number"] != json.Number("9007199254740993") {
		t.Fatalf("legacy response: %+v %v", old, err)
	}
	body.Store(`{"error":{"code":"not_found","message":"missing"}}`)
	_, fault, err = Call[value](ctx, c, Request{Operation: "result"})
	if err != nil || fault == nil || fault.Code != "not_found" {
		t.Fatalf("fault: %+v %v", fault, err)
	}
	for _, malformed := range []string{`{"data":{"number":"wrong"}}`, `{"data":{"number":1}} {}`, `{"extra":true}`} {
		body.Store(malformed)
		if _, _, err := Call[value](ctx, c, Request{Operation: "list"}); err == nil {
			t.Fatalf("accepted %s", malformed)
		}
	}
}
