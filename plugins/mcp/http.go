package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/liangyt123/stepharbor/src/service/wire"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const defaultMCPListen = "127.0.0.1:8790"
const maxHTTPCalls = 16

// The bridge remains a single-operator service. The external credential
// must never be the credential for the internal execution service.
func remoteHandler(server *mcp.Server, token, internalToken string) (http.Handler, error) {
	if !wire.ValidToken(token) || token == internalToken {
		return nil, fmt.Errorf("MCP HTTP requires a separate remote token (32..512 characters)")
	}
	for _, r := range token {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return nil, fmt.Errorf("MCP HTTP token must use base64url or hexadecimal characters")
		}
	}
	expected := sha256.Sum256([]byte(token))
	bridge := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
		Stateless: true, JSONResponse: true, MaxRequestBodyBytes: wire.MaxRequest + 4096, PropagateRequestCancellation: true,
	})
	slots := make(chan struct{}, maxHTTPCalls)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Path != "/mcp" || r.URL.RawQuery != "" {
			http.NotFound(w, r)
			return
		}
		// Only server-to-server clients; the trusted reverse proxy rewrites Host
		// to the loopback upstream. Do not trust forwarded host/origin headers.
		if !wire.LoopbackAddress(r.Host) || len(r.Header.Values("Origin")) != 0 {
			http.Error(w, "invalid host or origin", http.StatusForbidden)
			return
		}
		auth := r.Header.Values("Authorization")
		valid := false
		if len(auth) == 1 {
			scheme, secret, ok := strings.Cut(auth[0], " ")
			provided := sha256.Sum256([]byte(secret))
			valid = ok && strings.EqualFold(scheme, "Bearer") && subtle.ConstantTimeCompare(expected[:], provided[:]) == 1
		}
		if !valid {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			w.Header().Set("Retry-After", "1")
			http.Error(w, "MCP request capacity exceeded", http.StatusServiceUnavailable)
			return
		}
		bridge.ServeHTTP(w, r)
	}), nil
}

func serveHTTP(ctx context.Context, server *mcp.Server, addr, token, internalToken string) error {
	if addr == "" {
		addr = defaultMCPListen
	}
	if !wire.LoopbackAddress(addr) {
		return fmt.Errorf("MCP HTTP listen address must be literal loopback IP:port; use a TLS reverse proxy")
	}
	handler, err := remoteHandler(server, token, internalToken)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	httpServer := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 40 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	done := make(chan error, 1)
	go func() { done <- httpServer.Serve(listener) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		// The internal wire client has a 25-second deadline. Allow bounded
		// graceful shutdown, then force-close any remaining HTTP connections.
		drain, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := httpServer.Shutdown(drain)
		if err != nil {
			_ = httpServer.Close()
		}
		serveErr := <-done
		if err != nil {
			return err
		}
		if !errors.Is(serveErr, http.ErrServerClosed) {
			return serveErr
		}
		return ctx.Err()
	}
}
