// Run a durable mock agent through the typed application API.
package main

import recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/examples/internal/demoruntime"
	"github.com/liangyt123/stepharbor/plugins/harness"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
)

const usage = "usage: serve | enqueue ID TASK | approve ID KEY yes/no | result ID"

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() (err error) {
	args := os.Args[1:]
	if len(args) == 0 {
		return errors.New(usage)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	path := os.Getenv("AGENT_DB")
	if path == "" {
		path = "agent-v2.db"
	}
	db, closeDB, err := demoruntime.OpenSQLite(path)
	if err != nil {
		return err
	}
	defer closeDB()
	if err := db.AutoMigrate(&toolReceipt{}); err != nil {
		return err
	}
	plan, err := buildHarness(MockModel{}, SQLTool{db}, func(_ context.Context, id, key string, a harness.Action) error {
		log.Printf("approval requested: job=%s key=%s action=%s input=%q", id, key, a.Kind, a.Input)
		return nil
	}, 10*time.Minute)
	if err != nil {
		return err
	}
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: appstorage.SQL(gormqueue.Store{DB: db}, "agent_v2"), OnError: func(err error) { log.Print(err) }, RecordCodec: recordcodec.RecordOptions{}})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, app.Close()) }()
	handle, err := stepharbor.Bind(app, plan)
	if err != nil {
		return err
	}
	if err := app.Start(ctx); err != nil {
		return err
	}
	switch {
	case args[0] == "serve" && len(args) == 1:
		return app.Wait()
	case args[0] == "enqueue" && len(args) == 3:
		return handle.Submit(ctx, args[1], harness.AgentState{Task: args[2], MaxTurns: 8})
	case args[0] == "approve" && len(args) == 4 && (args[3] == "yes" || args[3] == "no"):
		return handle.Signal(ctx, args[1], args[2], []byte(fmt.Sprintf("{\"approved\":%t}", args[3] == "yes")))
	case args[0] == "result" && len(args) == 2:
		wait, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		result, err := handle.Await(wait, args[1])
		if err != nil {
			return err
		}
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(result)
	default:
		return errors.New(usage)
	}
}
