// Run a typed branching workflow through the durable application API.
package main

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
	sqlitequeue "github.com/liangyt123/stepharbor/plugins/storage/sqlite"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type state struct {
	Text string
}

func buildPlan() (*workflow.Plan[state, string], error) {
	return workflow.Flow(recordcodec.RecordOptions{}, "greeting", "1", func(s state) string { return s.Text },
		workflow.Do("normalize", chooseGreeting).To("greet", "default"),
		workflow.Transform("greet", greet).To(),
		workflow.Transform("default", greetWorld),
	)
}

func chooseGreeting(_ context.Context, s state) (workflow.Outcome[state], error) {
	s.Text = strings.TrimSpace(s.Text)
	if s.Text == "" {
		return workflow.GoTo(s, "default"), nil
	}
	return workflow.GoTo(s, "greet"), nil
}

func greet(_ context.Context, s state) (state, error) {
	s.Text = "Hello, " + s.Text + "!"
	return s, nil
}

func greetWorld(_ context.Context, s state) (state, error) {
	s.Text = "Hello, world!"
	return s, nil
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
	result, err := stepharbor.RunFlow(ctx, stepharbor.Config{Storage: sqlitequeue.Storage(filepath.Join(dir, "app.db"))}, plan, "greeting-001", state{Text: " StepHarbor "})
	if err != nil {
		return err
	}
	fmt.Println(result)
	return nil
}
