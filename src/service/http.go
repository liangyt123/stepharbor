package service

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/liangyt123/stepharbor/src/service/wire"
)

func ValidToken(token string) bool { return wire.ValidToken(token) }

func LoopbackAddress(addr string) bool { return wire.LoopbackAddress(addr) }

type Client = wire.Client

func NewClient(endpoint, token string) (*Client, error) { return wire.NewClient(endpoint, token) }

// Handler uses one local operator token. It is not a multi-tenant or
// Internet-facing authorization scheme.
func Handler(registry *Registry, token string) (http.Handler, error) {
	if registry == nil || !ValidToken(token) {
		return nil, errors.New("service: registry and 32-512 byte operator token required")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/call", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		write := func(code int, response Response) {
			raw, err := json.Marshal(response)
			if err != nil || len(raw) > MaxResponse {
				code = 500
				raw, _ = json.Marshal(Failure("response_limit", "response exceeds server limit"))
			}
			w.WriteHeader(code)
			_, _ = w.Write(raw)
		}
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			write(401, Failure("unauthorized", "operator token required"))
			return
		}
		var req Request
		if err := Decode(http.MaxBytesReader(w, r.Body, MaxRequest), &req); err != nil {
			write(400, Failure("invalid_request", "malformed or oversized JSON request"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		write(200, registry.Call(ctx, req))
	})
	return mux, nil
}
