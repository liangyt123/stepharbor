package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor"
)

func request(t *testing.T, server *httptest.Server, method, path string, body any, want int, result any) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(method, server.URL+path, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != want {
		t.Fatalf("%s %s status=%d want=%d", method, path, res.StatusCode, want)
	}
	if result != nil {
		if err := json.NewDecoder(res.Body).Decode(result); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGroupChatEndToEnd(t *testing.T) {
	for _, n := range []int{1, 500, 501, 1001} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			path := filepath.Join(t.TempDir(), "chat.db")
			s, err := openChat(ctx, path, n)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			server := httptest.NewServer(s.routes())
			defer server.Close()
			m := message{ID: "m1", Seq: 1, From: 1, Body: "hello"}
			request(t, server, http.MethodPost, "/groups/demo/messages", m, 202, nil)
			request(t, server, http.MethodPost, "/groups/demo/messages", m, 202, nil)
			conflict := m
			conflict.Body = "changed"
			request(t, server, http.MethodPost, "/groups/demo/messages", conflict, 409, nil)
			var history []message
			request(t, server, http.MethodGet, "/groups/demo/messages?user=1", nil, 200, &history)
			if len(history) != 1 || history[0].Body != m.Body {
				t.Fatal(history)
			}
			server.Close()
			if err := s.app.Shutdown(ctx); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s, err = openChat(ctx, path, n)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			server = httptest.NewServer(s.routes())
			defer server.Close()
			request(t, server, http.MethodPost, "/groups/demo/messages", m, 202, nil)
			var report stepharbor.FanOutResult[fanout]
			for {
				res, err := server.Client().Get(server.URL + "/messages/m1/status")
				if err != nil {
					t.Fatal(err)
				}
				status := res.StatusCode
				if status == 200 {
					err = json.NewDecoder(res.Body).Decode(&report)
				}
				res.Body.Close()
				if err != nil {
					t.Fatal(err)
				}
				if status == 200 {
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
			if !report.Completed || !report.Data.Done || report.Data.Online != n/2 || report.Data.Shards != shardCount(n) {
				t.Fatal(report)
			}
			var intents int64
			if err := s.store.db.Model(&delivery{}).Count(&intents).Error; err != nil || intents != int64(n/2) {
				t.Fatalf("intents=%d err=%v", intents, err)
			}
		})
	}
}
