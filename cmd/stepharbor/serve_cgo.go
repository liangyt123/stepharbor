//go:build cgo

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/liangyt123/stepharbor"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/plugins/storage/sqlite"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/service"
	"github.com/liangyt123/stepharbor/src/service/wire"
	"github.com/liangyt123/stepharbor/src/workflow"
)

const sqliteServiceEnabled = true

func serveCommand(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := flags.String("listen", "127.0.0.1:8787", "literal loopback IP and port")
	db := flags.String("db", "stepharbor-agent.db", "SQLite database path")
	if err := flags.Parse(args); err != nil {
		return err
	}
	token := os.Getenv("STEPHARBOR_TOKEN")
	if flags.NArg() != 0 || !wire.LoopbackAddress(*addr) || !wire.ValidToken(token) {
		return errors.New("serve: loopback listen and STEPHARBOR_TOKEN (32-512 bytes) required")
	}
	return serve(ctx, *addr, *db, token)
}

func serve(ctx context.Context, addr, db, token string) error {
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: sqlite.Storage(db), RecordCodec: recordcodec.RecordOptions{}, Workers: 4})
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
	double, err := stepharbor.BindTask(app, "agent-double", "1", func(_ context.Context, n int64) (int64, error) { return n * 2, nil })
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
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 25 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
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
