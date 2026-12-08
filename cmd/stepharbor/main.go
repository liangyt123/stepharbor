// stepharbor is a local operator CLI. The serve command registers only a
// bounded demonstration graph and task; applications register their own plans.
package main

import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/liangyt123/stepharbor"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/service"
	"github.com/liangyt123/stepharbor/src/workflow"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: stepharbor serve [flags] | call [request.json|-]")
	}
	token := os.Getenv("STEPHARBOR_TOKEN")
	switch args[0] {
	case "serve":
		flags := flag.NewFlagSet("serve", flag.ContinueOnError)
		addr := flags.String("listen", "127.0.0.1:8787", "literal loopback IP and port")
		db := flags.String("db", "stepharbor-agent.db", "SQLite database path")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 || !service.LoopbackAddress(*addr) || !service.ValidToken(token) {
			return errors.New("serve: loopback listen and STEPHARBOR_TOKEN (32-512 bytes) required")
		}
		return serve(ctx, *addr, *db, token)
	case "call":
		if len(args) > 2 {
			return errors.New("call accepts a JSON file or stdin (-)")
		}
		var reader io.Reader = os.Stdin
		if len(args) == 2 && args[1] != "-" {
			f, err := os.Open(args[1])
			if err != nil {
				return err
			}
			defer f.Close()
			reader = f
		}
		raw, err := io.ReadAll(io.LimitReader(reader, service.MaxRequest+1))
		if err != nil || len(raw) > service.MaxRequest {
			return errors.New("call: request too large")
		}
		var req service.Request
		if err := service.Decode(bytes.NewReader(raw), &req); err != nil {
			return err
		}
		endpoint := os.Getenv("STEPHARBOR_URL")
		if endpoint == "" {
			endpoint = "http://127.0.0.1:8787"
		}
		client, err := service.NewClient(endpoint, token)
		if err != nil {
			return err
		}
		response, err := client.Call(ctx, req)
		if err != nil {
			return err
		}
		if err := json.NewEncoder(os.Stdout).Encode(response); err != nil {
			return err
		}
		if response.Error != nil {
			return errors.New(response.Error.Code)
		}
		return nil
	default:
		return errors.New("unknown command")
	}
}

func serve(ctx context.Context, addr, db, token string) error {
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: appstorage.SQLite(db), Workers: 4, RecordCodec: recordcodec.RecordOptions{}})
	if err != nil {
		return err
	}
	defer app.Close()
	type task = dag.Task[int64, int64]
	plan, err := workflow.Flow(recordcodec.RecordOptions{}, "sum-node", "1", func(t task) int64 { return t.Input }, workflow.Transform("sum", func(_ context.Context, t task) (task, error) {
		const limit int64 = 1000000000000
		for _, p := range t.Parents {
			if p.Value > limit || p.Value < -limit {
				return t, errors.New("parent outside numeric bound")
			}
			t.Input += p.Value
			if t.Input > limit || t.Input < -limit {
				return t, errors.New("sum outside numeric bound")
			}
		}
		return t, nil
	}))
	if err != nil {
		return err
	}
	h, err := stepharbor.BindDAG(app, "agent-sum", "1", dag.Limits{MaxNodes: 100, MaxParallel: 4}, plan)
	if err != nil {
		return err
	}
	registry := service.NewRegistry()
	err = service.RegisterGraph(registry, service.Descriptor{
		Name: "sum", Description: "Demonstration: sum a bounded integer and successful parent results.",
		InputSchema: json.RawMessage(`{"type":"integer","minimum":-1000000,"maximum":1000000}`),
		MaxNodes:    100, MaxParallel: 4,
	}, h, func(n int64) error {
		if n < -1000000 || n > 1000000 {
			return errors.New("input outside numeric bound")
		}
		return nil
	})
	if err != nil {
		return err
	}
	double, err := stepharbor.BindTask(app, "agent-double", "1", func(_ context.Context, n int64) (int64, error) {
		return n * 2, nil
	})
	if err != nil {
		return err
	}
	if err := service.RegisterHandle(registry, service.Descriptor{
		Name: "double", Kind: "task", Description: "Demonstration: double a bounded integer.",
		InputSchema: json.RawMessage(`{"type":"integer","minimum":-1000000,"maximum":1000000}`),
	}, double, func(n int64) error {
		if n < -1000000 || n > 1000000 {
			return errors.New("input outside numeric bound")
		}
		return nil
	}); err != nil {
		return err
	}
	handler, err := service.Handler(registry, token)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	if err := app.Start(ctx); err != nil {
		return err
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 25 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	log.Printf("StepHarbor local service listening on %s", listener.Addr())
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}
