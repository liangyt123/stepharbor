package httpkit

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/liangyt123/stepharbor/src/lifecycle"
)

// Serve runs an HTTP handler until ctx is canceled, then shuts it down.
func Serve(ctx context.Context, address string, handler http.Handler) error {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	server := &http.Server{
		Addr: address, Handler: handler,
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	select {
	case err := <-served:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdown); err != nil {
		return errors.Join(err, server.Close())
	}
	return nil
}

// Ingress binds before startup succeeds and stops accepting requests on the
// application's ingress drain signal. Force cancellation closes connections.
func Ingress(address string, handler http.Handler) lifecycle.DrainingComponent {
	return func(ctx context.Context, drain <-chan struct{}) (lifecycle.Runner, func(), error) {
		listener, err := net.Listen("tcp", address)
		if err != nil {
			return nil, nil, err
		}
		server := &http.Server{
			Addr: address, Handler: handler,
			ReadHeaderTimeout: 3 * time.Second,
			ReadTimeout:       10 * time.Second,
			WriteTimeout:      10 * time.Second,
			IdleTimeout:       30 * time.Second,
		}
		run := func(ctx context.Context) error {
			served := make(chan error, 1)
			go func() { served <- server.Serve(listener) }()
			select {
			case err := <-served:
				if errors.Is(err, http.ErrServerClosed) {
					return nil
				}
				return err
			case <-ctx.Done():
				err := server.Close()
				<-served
				return err
			case <-drain:
				err := server.Shutdown(ctx)
				if err != nil {
					err = errors.Join(err, server.Close())
				}
				<-served
				return err
			}
		}
		return run, func() { _ = server.Close(); _ = listener.Close() }, nil
	}
}
