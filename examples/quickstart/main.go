// Run a typed branching workflow through the durable application API.
package main

import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/liangyt123/stepharbor"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type state struct {
	Text string
}

func buildPlan() (*workflow.Plan[state, string], error) {
	// Declare the state, legal transitions, and final result before execution.
	return workflow.Build(workflow.Spec[state, string]{Codec: recordcodec.RecordOptions{}, Name: "greeting", Version: "1", Start: "normalize",
		Steps: map[string]workflow.Step[state]{
			"normalize": {Next: []string{"greet", "default"}, Run: func(_ context.Context, _ workflow.StepContext, s state) (workflow.Outcome[state], error) {
				// Normalize the input, then choose the next step based on business rules.
				s.Text = strings.TrimSpace(s.Text)
				if s.Text == "" {
					return workflow.GoTo(s, "default"), nil
				}
				return workflow.GoTo(s, "greet"), nil
			}},
			"greet": {Run: func(_ context.Context, _ workflow.StepContext, s state) (workflow.Outcome[state], error) {
				s.Text = "Hello, " + s.Text + "!"
				return workflow.Complete(s), nil
			}},
			"default": {Run: func(_ context.Context, _ workflow.StepContext, s state) (workflow.Outcome[state], error) {
				s.Text = "Hello, world!"
				return workflow.Complete(s), nil
			}},
		},
		Result: func(s state) string { return s.Text },
	})
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("", "stepharbor-quickstart-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	plan, err := buildPlan()
	if err != nil {
		return err
	}
	result, err := stepharbor.RunFlow(ctx, stepharbor.Config{Storage: appstorage.SQLite(filepath.Join(dir, "app.db")), RecordCodec: recordcodec.RecordOptions{}}, plan, "greeting-001", state{Text: " StepHarbor "})
	if err != nil {
		return err
	}
	fmt.Println(result)
	return nil
}
