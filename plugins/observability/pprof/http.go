// Package runtimeprofile serves opt-in Go runtime profiles on a separate listener.
package runtimeprofile

import (
	"log"
	"net"
	"net/http"
	"net/http/pprof"
	"runtime"
	"time"
)

// Start starts a pprof listener when enabled and returns its cleanup function.
func Start(enabled bool, address string) (func(), error) {
	if !enabled {
		return func() {}, nil
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	runtime.SetBlockProfileRate(1_000_000)
	previousMutex := runtime.SetMutexProfileFraction(10)
	server := &http.Server{Handler: handler(), ReadHeaderTimeout: 3 * time.Second, IdleTimeout: 30 * time.Second}
	go func() {
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			log.Printf("diagnostics listener: %v", err)
		}
	}()
	return func() {
		_ = server.Close()
		runtime.SetBlockProfileRate(0)
		runtime.SetMutexProfileFraction(previousMutex)
	}, nil
}

func handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	return mux
}
