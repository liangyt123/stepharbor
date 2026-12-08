// Run a data-defined workflow through a trusted application capability registry.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/plugins/codec/record"
	sqlitequeue "github.com/liangyt123/stepharbor/plugins/storage/sqlite"
	workflowplugin "github.com/liangyt123/stepharbor/plugins/workflow"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/httpkit"
	"github.com/liangyt123/stepharbor/src/service"
	"github.com/liangyt123/stepharbor/src/service/wire"
)

type valueInput struct {
	Value int `json:"value"`
}

func decodeValue(raw []byte) (valueInput, error) {
	var input valueInput
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return valueInput{}, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return valueInput{}, errors.New("trailing JSON")
	}
	if input.Value < 0 || input.Value > 1000 {
		return valueInput{}, errors.New("value must be between 0 and 1000")
	}
	return input, nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	token := os.Getenv("STEPHARBOR_TOKEN")
	if !wire.ValidToken(token) {
		log.Fatal("STEPHARBOR_TOKEN must be a private 32-512 character token")
	}
	dataDir := os.Getenv("WORKFLOW_APP_DIR")
	if dataDir == "" {
		dataDir = "workflow-data"
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		log.Fatal(err)
	}

	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: sqlitequeue.Storage(filepath.Join(dataDir, "workflow.db")), RecordCodec: record.RecordOptions{}, Workers: 4})
	if err != nil {
		log.Fatal(err)
	}
	defer app.Close()

	capabilities := workflowplugin.NewRegistry()
	err = capabilities.Register(workflowplugin.Capability{
		Name:        "math.add",
		Version:     "1",
		Description: "Add the input value to the outputs of its parent nodes.",
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"value":{"type":"integer","minimum":0,"maximum":1000}},"required":["value"]}`),
		Validate: func(raw json.RawMessage) error {
			_, err := decodeValue(raw)
			return err
		},
		Execute: func(ctx context.Context, raw json.RawMessage, parents []dag.Parent[workflowplugin.Result]) (json.RawMessage, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			input, err := decodeValue(raw)
			if err != nil {
				return nil, err
			}
			total := input.Value
			for _, parent := range parents {
				value, err := decodeValue(parent.Value.Output)
				if err != nil {
					return nil, err
				}
				total += value.Value
			}
			return json.Marshal(valueInput{Value: total})
		},
	})
	if err != nil {
		log.Fatal(err)
	}

	const maxNodes = 64
	const maxParallel = 8
	binding, err := workflowplugin.BindDAG(
		app, record.RecordOptions{}, "workflow-runtime", "1",
		dag.Limits{MaxNodes: maxNodes, MaxParallel: maxParallel}, capabilities,
	)
	if err != nil {
		log.Fatal(err)
	}

	registry := service.NewRegistry()
	err = service.RegisterGraph(registry, service.Descriptor{
		Name:        "workflow-runtime",
		Description: "Execute versioned workflows using registered application capabilities.",
		InputSchema: binding.InputSchema(),
		MaxNodes:    maxNodes,
		MaxParallel: maxParallel,
	}, binding.Handle, binding.ValidateInvocation)
	if err != nil {
		log.Fatal(err)
	}
	handler, err := service.Handler(registry, token)
	if err != nil {
		log.Fatal(err)
	}
	if err := app.Start(ctx); err != nil {
		log.Fatal(err)
	}

	log.Print("workflow service listening on http://127.0.0.1:8787")
	if err := httpkit.Serve(ctx, "127.0.0.1:8787", handler); err != nil && ctx.Err() == nil {
		log.Print(err)
	}
}
